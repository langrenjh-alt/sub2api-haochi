"""Rebuild the verified Linux/amd64 East release. No server access required."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tempfile
import zipfile


HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[1]
SPEC = json.loads((HERE / "release.json").read_text(encoding="utf-8"))


def check(ok, message):
    if not ok:
        raise SystemExit(message)


def sha(data):
    return hashlib.sha256(data).hexdigest()


def tree_hash(entries):
    return sha("".join(f"{h}  {path}\n" for path, h in sorted(entries.items())).encode())


def git(*args):
    return subprocess.check_output(["git", *args], cwd=ROOT).decode("utf-8")


def snapshot(dst):
    # The release was built from a Windows source export. Reconstruct its
    # original line endings in scratch only (including embedded SQL/prompts).
    names = git("ls-files", "-z", "--", "backend", "frontend", "docs/legal").split("\0")
    hashes = {}
    for name in names:
        if not name or name == "frontend/audit.json":
            continue
        src = ROOT / name
        check(not src.is_symlink() and ROOT in src.resolve().parents, "Unexpected link: " + name)
        data = src.read_bytes()
        if b"\0" not in data[:8000]:
            data = data.replace(b"\r\n", b"\n")
        mode = SPEC["eol"].get(name)
        if mode == "crlf":
            data = data.replace(b"\n", b"\r\n")
        elif mode is not None:
            lines = data.split(b"\n")
            for i in mode:
                lines[i] += b"\r"
            data = b"\n".join(lines)
        if not (name.endswith(("_test.go", ".spec.ts", ".test.ts")) or "/__tests__/" in name):
            hashes[name] = sha(data)
        out = dst / name
        out.parent.mkdir(exist_ok=True, parents=True)
        out.write_bytes(data)
        if src.suffix == ".sh":
            out.chmod(0o755)
    check(tree_hash(hashes) == SPEC["source_sha256"],
          "Source differs from the pinned release. Use the normal development build for newer changes.")
    print("Release source fingerprint OK", flush=True)


def build_ui(src, pnpm, env, offline):
    work = src / "frontend"
    subprocess.run([pnpm, "install", "--frozen-lockfile", "--ignore-scripts",
                    "--offline" if offline else "--prefer-offline"], cwd=work, env=env, check=True)
    subprocess.run([pnpm, "build"], cwd=work, env=env, check=True)
    web = src / "backend/internal/web/dist"
    current = {p.relative_to(web).as_posix(): sha(p.read_bytes())
               for p in web.rglob("*") if p.is_file()}
    check(tree_hash(current) == SPEC["web_sha256"],
          "Frontend assets differ; verify pinned Node, pnpm and build platform.")
    # Retain only the public content-addressed chunks used by older sessions.
    legacy = {}
    with zipfile.ZipFile(HERE / "legacy-web.zip") as z:
        for info in z.infolist():
            name = info.filename
            check(re.fullmatch(r"assets/[-\w.]+\.js", name) and name not in current
                  and name not in legacy, "Invalid/duplicate legacy asset: " + name)
            data = z.read(info)
            legacy[name] = sha(data)
            (web / name).write_bytes(data)
    check(tree_hash(legacy) == SPEC["legacy_assets_sha256"], "Legacy asset mismatch")
    check(tree_hash({**current, **legacy}) == SPEC["web_with_legacy_sha256"], "Web tree mismatch")
    print(f"Web assets verified: {len(current)} current, {len(legacy)} legacy", flush=True)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--output", type=Path, default=ROOT / "backend/bin/east")
    parser.add_argument("--offline", action="store_true", help="Use only local Go and pnpm caches")
    parser.add_argument("--test", action="store_true", help="Run the isolated PostgreSQL release gate")
    args = parser.parse_args()
    out = args.output.absolute()
    check(not out.exists() and not out.is_symlink(), "Choose a new --output; existing files are never replaced.")
    pnpm = shutil.which("pnpm.cmd" if os.name == "nt" else "pnpm")
    check(pnpm, "Install pnpm " + SPEC["pnpm"])
    env = dict(os.environ, GOWORK="off", GOFLAGS="")
    for key in ("GIT_DIR", "GIT_INDEX_FILE", "GIT_WORK_TREE", "GOOS", "GOARCH", "NODE_ENV"):
        env.pop(key, None)
    if args.offline:
        env["GOPROXY"] = "off"
    for cmd, version in [(["node", "-v"], SPEC["node"]), ([pnpm, "-v"], SPEC["pnpm"]),
                         (["go", "env", "GOVERSION"], SPEC["go"])]:
        actual = subprocess.check_output(cmd, env=env, cwd=ROOT / "backend", text=True).strip()
        check(actual == version, f"{cmd[0]} needs {version}; found {actual}")
    base = SPEC["base"]
    check(subprocess.run(["git", "cat-file", "-e", base + "^{commit}"], cwd=ROOT).returncode == 0,
          "Original base commit unavailable. Use a full Git clone, not a source ZIP or shallow clone.")
    with tempfile.TemporaryDirectory(prefix="east-release-") as tmp:
        # Go embedded the original checkout's base revision and dirty-tree flag.
        # Replay that real historical checkout in isolation, without changing
        # the caller's branch/index. Snapshot bytes come from the current tree.
        replay = Path(tmp) / "replay"
        subprocess.run(["git", "clone", "--quiet", "--no-checkout", str(ROOT), str(replay)],
                       env=env, check=True)
        subprocess.run(["git", "switch", "--quiet", "--detach", base],
                       cwd=replay, env=env, check=True)
        src = replay / "snapshot"
        snapshot(src)
        build_ui(src, pnpm, env, args.offline)
        if args.test:
            for name in ["gate.py", "suite.py", "results.py"]:
                shutil.copyfile(HERE / name, src / name)
            subprocess.run([sys.executable, "gate.py", "MODIFIED"], cwd=src, env=env, check=True)
        binary = Path(tmp) / "east"
        env.update(GOOS="linux", GOARCH="amd64", GOAMD64="v1", CGO_ENABLED="0")
        subprocess.run(["go", "build", "-mod=readonly", "-tags", "embed", "-trimpath", "-p", "4",
                        "-ldflags", SPEC["go_ldflags"], "-o", str(binary), "./cmd/server"],
                       cwd=src / "backend", env=env, check=True)
        digest = sha(binary.read_bytes())
        check(digest == SPEC["sha256"], "Unexpected executable SHA-256: " + digest)
        out.parent.mkdir(parents=True, exist_ok=True)
        with out.open("xb") as target, binary.open("rb") as built:
            shutil.copyfileobj(built, target)
        out.chmod(0o755)
        print("VERIFIED", digest, out, flush=True)


if __name__ == "__main__":
    main()
