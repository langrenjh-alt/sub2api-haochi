"""Team 5x one-window capacity forecast. All timestamps are Unix seconds."""
import math

WINDOW = 15 * 60
WARMUP = 180
MAX_GAP = 100
FRESH = 600
LEAD = 30 * 60



def calculate(now, rows, state):
    """Mutate the private rolling counters and return a scalar-only report.

    Rows are keyed by real account ID. A new seat's existing usage is not burn.
    Count the last delta on pause, never count jumps when it is re-enabled.
    """
    previous = state.get('seats', {})
    last = state.get('at', 0)
    if not 0 < now - last <= MAX_GAP:
        previous = {}
        state['samples'] = []
    active = measured = capacity = used = free = 0
    remaining = delta = 0
    current = {}
    for key, row in rows.items():
        ready = row['ready']
        if ready:
            active += 1
            capacity += row['slots']
            used += row['busy']
            free += max(0, row['slots'] - row['busy'])
        pct, reset, at = row['pct'], row['reset'], row['at']
        if (pct is None or not 0 <= pct <= 100 or not reset or reset <= now
                or not at or not -10 <= now - at <= FRESH):
            continue
        old = previous.get(key)
        if old and abs(reset - old[1]) <= 300 and at >= old[2]:
            # Reset times in provider headers jitter by several seconds.
            # Ignore backwards corrections to avoid charging those points twice.
            pct = max(pct, old[0])
            delta += pct - old[0]
        if ready:
            current[key] = [pct, reset, at]
            measured += 1
            remaining += 100 - pct
    samples = [s for s in state.get('samples', []) if now - s[0] <= WINDOW]
    samples.append([now, delta])
    state.update(at=now, seats=current, samples=samples)
    seconds = now - samples[0][0]
    # The delta on the very first point belongs to the previous interval.
    points = sum(s[1] for s in samples[1:])
    rate = eta = None
    if not active or (measured == active and remaining == 0):
        status = 'empty'
    elif measured != active:
        status = 'incomplete'
    elif seconds < WARMUP:
        status = 'warming'
    elif not points:
        status, rate = 'idle', 0
    else:
        eta = math.ceil(remaining * seconds / points)
        rate = round(points * 36 / seconds, 4)
        status = 'low' if eta <= LEAD else 'ok'
    return dict(generated_at=now, group_id=2, total_accounts=len(rows),
                ready_accounts=active, sampled_accounts=measured,
                slots_total=capacity, slots_used=used, slots_free=free,
                remaining_seats=round(remaining / 100, 4),
                burn_per_hour=rate, window_seconds=seconds,
                eta_seconds=eta, exhaust_at=None if eta is None else now + eta,
                replenish_at=None if eta is None else now + eta - LEAD,
                alert_minutes=LEAD // 60, status=status)
