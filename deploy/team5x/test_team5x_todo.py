import json
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

import team5x_digest as digest
from team5x_todo import tick


T = 1_800_000_000


def sample(at, status, **changes):
    eta = changes.pop('eta_seconds', {'low': 1800, 'ok': 1801}.get(status))
    row = dict(generated_at=at, group_id=2, status=status, eta_seconds=eta,
               replenish_at=None if eta is None else at + eta - 1800,
               exhaust_at=None if eta is None else at + eta,
               total_accounts=3, ready_accounts=2, sampled_accounts=2,
               remaining_seats=0 if status == 'empty' else 0.75)
    row.update(changes)
    return row


class TodoTests(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.summary = Path(temp.name) / 'summary.json'
        self.directory = Path(temp.name) / 'todos'
        self.directory.mkdir()
        self.tasks = self.directory / 'tasks.json'

    def send(self, at, status, *, now=None, **changes):
        self.summary.write_text(json.dumps(sample(at, status, **changes)), encoding='utf-8')
        return tick(self.summary, self.directory, at if now is None else now)

    def state(self):
        return json.loads(self.tasks.read_text(encoding='utf-8'))

    def test_one_persistent_task_per_shortage(self):
        self.assertEqual(self.send(T, 'low', private_detail=['never-persist']), 'opened')
        first = self.state()['active']
        self.assertIsInstance(first['id'], str)
        self.assertTrue(first['id'])
        self.assertEqual((first['opened_at'], first['reason']), (T, 'low'))
        for at, status in [(T + 30, 'low'), (T + 60, 'empty'), (T + 90, 'low')]:
            self.assertNotEqual(self.send(at, status, private_detail='never-persist'), 'opened')
            state = self.state()
            self.assertEqual(state['last_sample'], at)
            self.assertEqual(state['active']['id'], first['id'])
            self.assertEqual(state['active']['opened_at'], T)
            self.assertEqual(state['history'], [])
            self.assertNotIn('private_detail', json.dumps(state))
            self.assertNotIn('never-persist', json.dumps(state))

    def test_recovery_and_new_shortage_keep_newest_history_first(self):
        ids = []
        for at, counts in [(T, {}), (T + 300, dict(ready_accounts=0, sampled_accounts=0))]:
            self.assertEqual(self.send(at, 'empty', **counts), 'opened')
            task = self.state()['active']
            self.assertEqual(task['reason'], 'empty')
            self.assertNotIn(task['id'], ids)
            ids.insert(0, task['id'])
            for offset in (30, 130):
                self.send(at + offset, 'ok')
                self.assertEqual(self.state()['active']['id'], task['id'])
            self.assertEqual(self.send(at + 230, 'ok'), 'resolved')
            state = self.state()
            self.assertIsNone(state['active'])
            self.assertEqual([entry['id'] for entry in state['history']], ids)
            self.assertEqual(state['history'][0]['resolved_at'], at + 230)

    def test_invalid_or_uncertain_samples_never_open(self):
        cases = [('low', dict(group_id=3)), ('low', dict(sampled_accounts=1)),
                 ('low', dict(eta_seconds=1801)), ('low', dict(replenish_at=T + 1)),
                 ('low', dict(exhaust_at=T + 1801)), ('empty', dict(remaining_seats=1)),
                 ('empty', dict(sampled_accounts=1))]
        cases += [(status, {}) for status in ('ok', 'unknown', 'incomplete', 'warming', 'idle', 'stale')]
        for i, (status, overrides) in enumerate(cases):
            with self.subTest(status=status, changes=overrides):
                at = T + i * 30
                self.assertNotEqual(self.send(at, status, **overrides), 'opened')
                if self.tasks.exists():
                    self.assertIsNone(self.state()['active'])
                    self.assertEqual(self.state()['history'], [])

    def test_freshness_boundaries_are_inclusive(self):
        self.assertEqual(self.send(T - 300, 'low', now=T - 199), 'ignored')
        self.assertEqual(self.send(T - 120, 'empty', now=T - 131), 'ignored')
        self.assertEqual(self.send(T, 'low', now=T + 100), 'opened')
        self.send(T + 120, 'ok')
        self.send(T + 150, 'ok')
        self.send(T + 180, 'ok')
        self.assertEqual(self.send(T + 240, 'low', now=T + 230, eta_seconds=600), 'opened')

    def test_stale_or_future_recovery_does_not_close_task(self):
        self.send(T, 'low')
        self.send(T + 30, 'ok')
        self.send(T + 60, 'ok')
        before = self.tasks.read_bytes()
        for now in (T + 79, T + 191):
            self.assertEqual(self.send(T + 90, 'ok', now=now), 'ignored')
            self.assertEqual(self.tasks.read_bytes(), before)

    def test_replays_and_out_of_order_samples_do_not_advance_or_reset_recovery(self):
        self.send(T, 'low')
        self.send(T + 30, 'ok')
        self.send(T + 60, 'ok')
        before = self.tasks.read_bytes()
        for at, status in [(T + 60, 'ok'), (T + 60, 'low'), (T + 45, 'empty')]:
            self.send(at, status, now=T + 70)
            self.assertEqual(self.tasks.read_bytes(), before)
        self.assertEqual(self.send(T + 90, 'ok'), 'resolved')
        self.send(T + 60, 'low', now=T + 100)
        self.assertIsNone(self.state()['active'])

    def test_recovery_requires_contiguous_healthy_samples(self):
        self.send(T, 'low')
        for i, status in enumerate(('incomplete', 'warming', 'idle', 'unknown', 'low', 'empty')):
            with self.subTest(interruption=status):
                at = T + i * 90
                self.send(at + 30, 'ok')
                self.send(at + 60, 'ok')
                self.send(at + 90, status)
                self.assertEqual(self.state()['history'], [])
        self.send(T + 570, 'ok')
        self.send(T + 600, 'ok')
        self.send(T + 701, 'ok')
        self.send(T + 731, 'ok')
        self.assertIsNotNone(self.state()['active'])
        self.assertEqual(self.send(T + 761, 'ok'), 'resolved')

    def test_corrupt_files_do_not_replace_state(self):
        self.send(T, 'low')
        for path in (self.summary, self.tasks):
            with self.subTest(corrupt=path.name):
                self.summary.write_text(json.dumps(sample(T + 30, 'low')), encoding='utf-8')
                path.write_bytes(b'{"unfinished":')
                before = self.tasks.read_bytes()
                try:
                    tick(self.summary, self.directory, T + 30)
                except (ValueError, RuntimeError):
                    pass
                self.assertEqual(self.tasks.read_bytes(), before)

    def test_inconsistent_reports_and_invalid_forecast_do_not_open(self):
        for i, (status, changes) in enumerate([
            ('empty', dict(eta_seconds=1800)), ('low', dict(replenish_at=T + 3600)),
            ('low', dict(sampled_accounts=1)), ('low', dict(eta_seconds=2000)),
            ('low', dict(remaining_seats=-1)), ('empty', dict(remaining_seats=1)),
        ]):
            self.send(T + 30 * i, status, **changes)
            self.assertIsNone(self.state()['active'])

    def test_existing_digest_shows_task_and_recovery_without_new_sender(self):
        with patch.object(digest, 'ROOT', self.directory), patch.object(digest, 'TASKS', self.tasks):
            (self.directory / 'public').mkdir()
            self.summary = self.directory / 'public' / 'summary.json'
            metrics = dict(slots_used=7, slots_free=53, slots_total=60, window_seconds=900, burn_per_hour=3)
            self.send(T, 'low', **metrics)
            task = self.state()['active']['id']
            body, urgent = digest.render(T)
            self.assertTrue(urgent)
            self.assertIn(task, body)
            self.assertIn('待处理', body)
            self.assertIn('/admin/team5x', body)
            self.send(T + 30, 'ok', **metrics)
            self.assertIn('待核实', digest.render(T + 30)[0])
            self.send(T + 60, 'ok', **metrics)
            self.send(T + 90, 'ok', **metrics)
            body, urgent = digest.render(T + 90)
            self.assertFalse(urgent)
            self.assertIn(task, body)
            self.assertIn('风险已解除', body)
            self.send(T + 120, 'ok', **metrics, last_alert_at=T + 91)
            self.assertNotIn(task, digest.render(T + 120)[0])
            self.send(T + 150, 'empty', **metrics)
            self.tasks.write_bytes(b'{')
            body, urgent = digest.render(T + 150)
            self.assertTrue(urgent)
            self.assertIn('暂无可用额度', body)
            self.assertIn('待更新', body)
            self.assertFalse(digest.render(T + 251)[1])


if __name__ == '__main__':
    unittest.main()
