"""Optional block for the existing 10-minute digest. No separate sender."""
import datetime as dt
import json
from pathlib import Path

ROOT = Path('/var/lib/east-team5x')
TASKS = Path('/var/lib/east-team5x-todo/tasks.json')
CST = dt.timezone(dt.timedelta(hours=8))


def clock(epoch):
    return dt.datetime.fromtimestamp(epoch, CST).strftime('%m-%d %H:%M')


def todo_line(now, report):
    """Read-only. Failure here must not suppress the original summary or alert."""
    try:
        state = json.loads(TASKS.read_text(encoding='utf-8'))
        if not -10 <= now - state['last_sample'] <= 100:
            return '补号待办状态待更新'
        active = state['active']
        if active:
            opened = dt.datetime.fromtimestamp(active['opened_at'], CST)
            label = '待处理' if report['status'] in ('low', 'empty') else '待核实'
            return f"补号待办 {opened:T%Y%m%d-%H%M%S} · {label} · [查看号池](https://sub.9l9.top/admin/team5x)"
        if report['status'] in ('low', 'empty'):
            return None  # The original low/empty alert is always shown.
        if state['history']:
            last = state['history'][0]
            if now - 86400 <= last['resolved_at'] <= now and last['resolved_at'] > (report.get('last_alert_at') or 0):
                opened = dt.datetime.fromtimestamp(last['opened_at'], CST)
                return f"补号待办 {opened:T%Y%m%d-%H%M%S} · 风险已解除"
        if report['status'] == 'ok':
            return '补号待办 · 暂无'
    except FileNotFoundError:
        return None
    except Exception:
        return '补号待办状态待更新'
    return None


def render(now):
    title = '**9L9 · Team 5x**'
    try:
        data = json.loads((ROOT / 'public' / 'summary.json').read_text())
        status = data['status']
        if data['group_id'] != 2 or not -10 <= now - data['generated_at'] <= 100 or status == 'stale':
            return title + ' · 采集待更新', False
        ready = data['ready_accounts']
        valid = data['sampled_accounts']
        lines = [title + f" · 可调度 {ready}/{data['total_accounts']} 个账号",
                 f"并发 {data['slots_used']}/{data['slots_total']} · 空闲 {data['slots_free']}"]
        if valid:
            lines.append(f"本轮 7 天剩 {data['remaining_seats']:.2f} 个满额账号" +
                         (f"（仅 {valid}/{ready} 个有读数）" if valid < ready else ""))
        urgent = status in ('low', 'empty')
        if status in ('ok', 'low'):
            minutes = (data['eta_seconds'] + 59) // 60
            hours, rem = divmod(minutes, 60)
            duration = (f'{hours} 小时 ' if hours else '') + f'{rem} 分钟'
            lines.append(f"近 {data['window_seconds']/60:.0f} 分钟消耗 {data['burn_per_hour']:.2f} 个/小时 · 还能用约 {duration}")
            action = '🔴 请立即补号' if urgent else '建议 ' + clock(data['replenish_at']) + ' 前补号'
            lines.append(f"预计 {clock(data['exhaust_at'])} 用完 · {action}")
        else:
            lines.append({'empty': '🔴 暂无可用额度或账号，请检查并补号', 'warming': '正在积累 3 分钟样本',
                          'incomplete': '额度读数不全，暂不预测', 'idle': '暂未观测到消耗，暂不预测'}[status])
        todo = todo_line(now, data)
        if todo:
            lines.append(todo)
        return '  \n'.join(lines), urgent
    except Exception:
        return title + ' · 采集待更新', False


def accepted():
    (ROOT / 'receipts' / 'accepted').touch(mode=0o640)
