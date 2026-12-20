"""Record one operator task per Team 5x shortage using only the scalar report."""
import datetime as dt
import json
import math
import os
from pathlib import Path
import tempfile
import time

SUMMARY = Path('/var/lib/east-team5x/public/summary.json')
DIRECTORY = Path('/var/lib/east-team5x-todo')
CST = dt.timezone(dt.timedelta(hours=8))
HISTORY_LIMIT = 100


def _signal(report, at):
    status = report.get('status')
    ready, total, sampled = (report.get(k) for k in
                             ('ready_accounts', 'total_accounts', 'sampled_accounts'))
    if not all(type(n) is int for n in (ready, total, sampled)) or not 0 <= sampled <= ready <= total:
        return None
    remaining = report.get('remaining_seats')
    if type(remaining) not in (int, float) or not math.isfinite(remaining) or not 0 <= remaining <= ready:
        return None
    if (status == 'empty' and sampled == ready and remaining == 0
            and all(report.get(k) is None for k in ('eta_seconds', 'exhaust_at', 'replenish_at'))):
        return status
    eta = report.get('eta_seconds')
    if (ready == 0 or sampled != ready or remaining <= 0 or type(eta) is not int or eta <= 0
            or report.get('exhaust_at') != at + eta or report.get('replenish_at') != at + eta - 1800):
        return None
    if (status == 'low' and eta <= 1800) or (status == 'ok' and eta > 1800):
        return status
    return None


def _save(path, state):
    # A reader always observes either the old complete file or the new one.
    fd, tmp = tempfile.mkstemp(dir=path.parent, prefix='.tasks-')
    try:
        with os.fdopen(fd, 'w', encoding='utf-8') as f:
            json.dump(state, f, allow_nan=False, separators=(',', ':'))
            f.flush()
            os.fsync(f.fileno())
        os.chmod(tmp, 0o640)
        os.replace(tmp, path)
    finally:
        Path(tmp).unlink(missing_ok=True)


def tick(summary, directory, now):
    report = json.loads(summary.read_text(encoding='utf-8'))
    at = report.get('generated_at')
    if report.get('group_id') != 2 or type(at) is not int or not -10 <= now - at <= 100:
        return 'ignored'
    path = directory / 'tasks.json'
    state = (json.loads(path.read_text(encoding='utf-8')) if path.exists() else
             dict(last_sample=0, healthy=0, active=None, history=[]))
    previous = state['last_sample']
    if at <= previous:
        return 'unchanged'
    active, history = state['active'], state['history']
    if not isinstance(history, list) or (active is not None and not isinstance(active, dict)):
        raise ValueError('invalid task state')
    status = _signal(report, at)
    state['last_sample'] = at
    if at - previous > 100 or status != 'ok':
        state['healthy'] = 0
    result = 'updated'
    if status in ('low', 'empty') and active is None:
        task_id = dt.datetime.fromtimestamp(at, CST).strftime('T%Y%m%d-%H%M%S')
        state['active'] = dict(id=task_id, opened_at=at, reason=status,
                               exhaust_at=report.get('exhaust_at') if status == 'low' else None,
                               ready_accounts=report['ready_accounts'],
                               remaining_seats=report['remaining_seats'])
        result = 'opened'
    elif status == 'ok' and active is not None:
        state['healthy'] += 1
        if state['healthy'] >= 3:
            state['history'] = [dict(active, resolved_at=at)] + history[:HISTORY_LIMIT - 1]
            state.update(active=None, healthy=0)
            result = 'resolved'
    _save(path, state)
    return result


if __name__ == '__main__':
    # systemd serializes this single writer. Never call a sender or the account API.
    try:
        change = tick(SUMMARY, DIRECTORY, int(time.time()))
    except Exception as exc:
        raise SystemExit('team5x_todo_error=' + type(exc).__name__) from None
    if change in ('opened', 'resolved'):
        print('team5x_todo=' + change)
