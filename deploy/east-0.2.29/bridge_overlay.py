"""Generate an isolated Go build overlay for a short-lived gateway bridge.

Run with --backend <checkout>/backend. The sole stdout line is the absolute
path to pass to 'go build -overlay=...'. Never use the resulting binary as
the permanent service. The normal service owns shared jobs and Redis snapshot
maintenance. Ordinary startup (including migrations) still uses the real DB.

This tool reads Go files, writes private build inputs outside the checkout,
does not contact a service, and does not edit the checkout or set GOFLAGS.
"""

import argparse
import json
from pathlib import Path
import re
import subprocess
import sys
import tempfile


# Explicit lists: a change in the set of wire startup sites requires review.
# Retain per-process workers responsible for hot-path accounting and logging.
KEEP = set("""TimingWheelService DeferredService OpsSystemLogSink AuditLogService
OpsIngressRejectAggregator UserPlatformQuotaUsageFlusher""".split())
PAUSE = set("""BatchImageCleanupService TokenRefreshService OpenAIQuotaAutoResetService
CNProviderBalanceCheckService DashboardAggregationService UsageCleanupService
AccountExpiryService OpenAICodexVersionSyncService ClaudeCodeVersionSyncService
ProxyExpiryService SubscriptionExpiryService SchedulerSnapshotService OpsMetricsCollector
OpsAggregationService OpsAlertEvaluatorService OpsCleanupService IdempotencyCleanupService
GeminiCachedContentService ScheduledTestRunnerService OpsScheduledReportService
PaymentOrderExpiryService ChannelMonitorRunner ChannelMonitorV2Aggregator""".split())
EXTRA = {
    "batch_image_worker_runtime.go": "BatchImageWorkerRuntime",
    "ollama_cloud_usage.go": "OllamaCloudUsageService",
    "opencode_go_usage.go": "OpenCodeGoUsageService",
    "upstream_billing_probe.go": "UpstreamBillingProbeService",
}


def require(ok, detail):
    if not ok:
        raise ValueError("bridge overlay rejected source: " + detail)


def edit_func(src, name, transform):
    """Match a reviewed top-level gofmt function, not a similarly named call."""
    pat = re.compile(r"(?ms)^func (?:\([^)\n]+\) )?" + re.escape(name) + r"\(.*?^\}")
    hits = list(pat.finditer(src))
    require(len(hits) == 1, name + " expected exactly once")
    match = hits[0]
    before = match.group()
    after = transform(before)
    require(before != after, name + " would not change")
    require(before.split("{", 1)[0] == after.split("{", 1)[0], name + " signature changed")
    return src[:match.start()] + after + src[match.end():]


def replace_once(src, old, new):
    require(src.count(old) == 1, "expected one " + old[:85])
    return src.replace(old, new, 1)


def pause(body):
    # Constructors still allocate non-nil state and cancellation functions.
    lines = re.findall(r"(?m)^\t\w+\.Start\(\)$", body)
    require(len(lines) == 1, body.splitlines()[0] + " startup mismatch")
    return replace_once(body, lines[0], "\t// Bridge: primary owns this scheduled job.")


def guard_wire(src):
    def active(s):
        pattern = r"(?ms)^func Provide(\w+)\(.*?^\}"
        return {k for k, body in ((m[1], m[0]) for m in re.finditer(pattern, s))
                if re.search(r"(?m)^\s*\w+\.Start\(\)$", body)}

    known = KEEP | PAUSE | {"BackupService"}
    require(active(src) == known, "wire Start() drift " + str(sorted(known ^ active(src))))
    for name in sorted(PAUSE):
        src = edit_func(src, "Provide" + name, pause)

    # Never delete another process's slots, even if the runtime environment
    # forgot SUB2API_ROLLING_OVERLAP=1. Keep normal slot acquisition, heartbeats,
    # release and the account-load cache. The regular binary still needs the flag.
    def concurrency(body):
        block = re.findall(r'(?ms)^\t// During a rolling release,.*?^\t\}\n', body)
        require(len(block) == 1 and "CleanupStaleProcessSlots" in block[0]
                and "SUB2API_ROLLING_OVERLAP" in block[0], "rolling guard not recognized")
        body = replace_once(body, block[0],
                            '\tlogger.LegacyPrintf("service.concurrency", '
                            '"Temporary gateway bridge: shared background jobs disabled")\n')
        return replace_once(body, "\t\tsvc.StartSlotCleanupWorker(accountRepo, "
                            "cfg.Gateway.Scheduling.SlotCleanupInterval)\n", "")

    src = edit_func(src, "ProvideConcurrencyService", concurrency)
    src = edit_func(src, "ProvideUserMessageQueueService", lambda s: replace_once(s,
                    "\tif cfg.Gateway.UserMessageQueue.CleanupIntervalSeconds > 0 {\n"
                    "\t\tsvc.StartCleanupWorker(time.Duration(cfg.Gateway.UserMessageQueue."
                    "CleanupIntervalSeconds) * time.Second)\n\t}\n", ""))
    require(active(src) == KEEP | {"BackupService"}, "unexpected worker left enabled")
    for needle in ("StartAuthCacheInvalidationSubscriber(", "StartRuntimeSettingsRefresh(",
                   "NewSchedulerSnapshotService(", "SetAccountLoadBatchCacheTTL("):
        require(needle in src, "missing request-path hook " + needle)
    return src


def edits(backend):
    service = backend / "internal" / "service"
    require((backend / "go.mod").is_file(), "backend/go.mod not found")
    converted = {}

    def change(filename, fn):
        path = service / filename
        require(not path.is_symlink() and backend in path.resolve().parents, filename)
        src = path.read_text(encoding="utf-8")
        result = fn(src)
        require(result != src, filename + " is unchanged")
        converted[path] = result

    change("wire.go", guard_wire)
    for filename, name in EXTRA.items():
        change(filename, lambda src: edit_func(src, "Provide" + name, pause))

    # These constructors start goroutines directly and Stop waits on done.
    # Return valid, already-stopped objects so cleanup cannot wait indefinitely.
    def disable_loop(body, call):
        body = replace_once(body, "ctx, cancel := context.WithCancel(context.Background())",
                            "_, cancel := context.WithCancel(context.Background())")
        return replace_once(body, "\tgo " + call + "\n",
                            "\t// Bridge: no worker owns done; satisfy Stop now.\n"
                            "\tcancel()\n\tclose(r.done)\n")

    for filename, name, call in (
        ("fingerprint_runner.go", "ProvideFingerprintRunner", "r.loop(ctx)"),
        ("group_ip_rotation.go", "ProvideGroupIPRotationRunner", "r.loop(ctx, store)"),
    ):
        change(filename, lambda src: edit_func(src, name, lambda s: disable_loop(s, call)))

    # Keep the cron object allocated so configuration and Stop are still safe.
    # Do not start its clock, recover records, or reclaim live peer backups.
    def backup(body):
        require("s.cronSched = cron.New()" in body and "s.recoverStaleRecords()" in body
                and "s.cronSched.Start()" in body, "backup startup changed")
        return body.split("{", 1)[0] + "{\n\ts.cronSched = cron.New()\n}"

    change("backup_service.go", lambda src: edit_func(src, "Start", backup))
    # Preserve initial catalog loading and local pricing/override data.
    change("pricing_service.go", lambda src: edit_func(src, "Initialize",
           lambda s: replace_once(s, "\ts.startUpdateScheduler()\n",
                                  "\t// Bridge: leave the update timer to the primary.\n")))
    return converted


def main():
    p = argparse.ArgumentParser(description=__doc__)
    base = Path(__file__).resolve().parent
    p.add_argument("--backend", type=Path, default=base.parent / "pool229" / "backend")
    p.add_argument("--out-dir", type=Path, default=base,
                   help="Parent directory for a new, uniquely named overlay directory")
    p.add_argument("--check", action="store_true", help="validate only; don't write files")
    opts = p.parse_args()
    backend = opts.backend.resolve(strict=True)
    parent = opts.out_dir.resolve()
    require(backend.parent not in (parent, *parent.parents), "output must be outside checkout")
    changes = edits(backend)
    formatted = {}
    for path, text in changes.items():
        # Run on stdin, never 'gofmt -w' against checkout paths.
        fmt = subprocess.run(["gofmt"], input=text.encode(), stdout=subprocess.PIPE, check=True)
        formatted[path] = fmt.stdout
    print(f"Validated {len(formatted)} overlay sources. Temporary bridge only.", file=sys.stderr)
    if opts.check:
        return
    parent.mkdir(parents=True, exist_ok=True)
    folder = Path(tempfile.mkdtemp(dir=parent, prefix="east-bridge-"))
    mapping = {}
    for path, content in formatted.items():
        dest = folder / path.name
        with dest.open("xb") as out:
            out.write(content)
        mapping[str(path)] = str(dest)
    overlay = folder / "overlay.json"
    with overlay.open("x", encoding="utf-8") as out:
        json.dump({"Replace": mapping}, out, indent=2)
    print(overlay)


if __name__ == "__main__":
    main()
