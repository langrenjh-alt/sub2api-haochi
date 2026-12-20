"""Local read-only collector for 9L9. No customer payloads or account names."""
import datetime as dt
import json
import os
from pathlib import Path
import subprocess
import time

from forecast import calculate

ROOT = Path('/var/lib/east-team5x')
PRIVATE = ROOT / 'state.json'
PUBLIC = ROOT / 'public' / 'summary.json'
CONFIG = Path('/srv/tl18/app/east/config.yaml')

# Mirror ListGroupAccountCapacity, without reading credentials, prompts or emails.
# A NULL left-join row means an existing empty group, distinct from a wrong DB.
SQL = """
SELECT DISTINCT a.id, a.concurrency,
  (a.status='active' AND a.schedulable AND a.fingerprint_hold_count=0
   AND NOT a.rate_limit_monitor_permanent
   AND (a.rate_limit_monitor_until IS NULL OR a.rate_limit_monitor_until<=now())
   AND (a.temp_unschedulable_until IS NULL OR a.temp_unschedulable_until<=now())
   AND (a.expires_at IS NULL OR a.expires_at>now() OR NOT a.auto_pause_on_expired)
   AND (a.overload_until IS NULL OR a.overload_until<=now())
   AND (a.rate_limit_reset_at IS NULL OR a.rate_limit_reset_at<=now())),
  a.extra->>'codex_7d_used_percent', a.extra->>'codex_7d_reset_at',
  a.extra->>'codex_usage_updated_at', a.parent_account_id
FROM groups g
LEFT JOIN account_groups ag ON ag.group_id=g.id
LEFT JOIN accounts a ON a.id=ag.account_id AND a.deleted_at IS NULL
WHERE g.id=2 AND g.status='active' AND g.deleted_at IS NULL AND g.platform='openai'
  AND lower(g.name)='team5x' AND current_database()='sub2api'
  AND current_setting('port')='28432' AND current_setting('transaction_read_only')='on'
  AND NOT pg_is_in_recovery()
"""


def stamp(value):
    return int(dt.datetime.fromisoformat(value).timestamp()) if value else None


def collect():
    import yaml
    import redis
    cfg = yaml.safe_load(CONFIG.read_text())
    db, cache = cfg['database'], cfg['redis']
    if ((db['host'], int(db['port']), db['dbname']) != ('127.0.0.1', 28432, 'sub2api')
            or (cache['host'], int(cache['port']), int(cache['db'])) != ('127.0.0.1', 26379, 0)):
        raise ValueError('unexpected local service')
    cmd = ['/usr/bin/psql', '-XAtqw', '-v', 'ON_ERROR_STOP=1', '-h', '127.0.0.1',
           '-p', '28432', '-U', db['user'], '-d', 'sub2api']
    env = dict(PGPASSWORD=db['password'], PGCONNECT_TIMEOUT='3',
               PGOPTIONS='-c default_transaction_read_only=on -c statement_timeout=3s -c lock_timeout=300ms')
    data = subprocess.run(cmd, input=SQL, text=True, capture_output=True, timeout=7,
                          check=True, env=env).stdout.splitlines()
    if not data:
        raise ValueError('group unavailable')
    rows = {}
    for line in data:
        key, slots, ready, pct, reset, at, parent = line.split('|')
        if not key:
            continue
        if parent or not key.isdigit():
            raise ValueError('unsupported shadow account')
        try:
            usage = (float(pct), stamp(reset), stamp(at))
        except (ValueError, OverflowError):
            usage = (None, None, None)
        rows[key] = dict(slots=int(slots), busy=0, ready=ready == 't',
                         pct=usage[0], reset=usage[1], at=usage[2])
    active = [k for k, r in rows.items() if r['ready']]
    if active:
        ttl = int((cfg.get('gateway') or {}).get('concurrency_slot_ttl_minutes', 30)) * 60
        with redis.Redis(host='127.0.0.1', port=26379, password=cache['password'],
                         db=0, socket_connect_timeout=2, socket_timeout=2) as r:
            now = r.time()[0]
            pipe = r.pipeline(transaction=False)
            for k in active:
                pipe.zcount('concurrency:account:' + k, '(' + str(now - ttl), '+inf')
                pipe.zcount('concurrency:live:account:' + k, '(' + str(now - 60), '+inf')
            counts = pipe.execute()
            for i, k in enumerate(active):
                rows[k]['busy'] = sum(counts[2*i:2*i+2])
    return rows


def save(path, obj, mode=0o600):
    tmp = path.with_suffix('.tmp')
    with tmp.open('w') as f:
        os.fchmod(f.fileno(), mode)
        json.dump(obj, f, allow_nan=False, separators=(',', ':'))
    os.replace(tmp, path)


def tick():
    rows = collect()
    now = int(time.time())
    state = json.loads(PRIVATE.read_text()) if PRIVATE.exists() else {}
    report = calculate(now, rows, state)
    try:
        accepted = int((ROOT / 'receipts' / 'accepted').stat().st_mtime)
    except OSError:
        accepted = None
    report.update(push_enabled=(ROOT / 'digest-enabled').is_file(), last_alert_at=accepted)
    save(PRIVATE, state)
    save(PUBLIC, report, 0o640)


if __name__ == '__main__':
    while True:
        started = time.monotonic()
        try:
            tick()
        except Exception as exc:
            # Keep connection strings and identifiers out of service logs.
            print('collector_error=' + type(exc).__name__, flush=True)
        time.sleep(max(1, 30 - (time.monotonic() - started)))
