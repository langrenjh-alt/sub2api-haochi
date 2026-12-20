import json
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

import forecast
import team5x_digest as digest


def seat(pct, at, ready=True, reset=600000, busy=5):
    return dict(ready=ready, slots=40, busy=busy, pct=pct, at=at, reset=reset)


class ForecastTests(unittest.TestCase):
    def setUp(self):
        self.state = {}

    def snap(self, t, **rows):
        return forecast.calculate(t, rows, self.state)

    def test_threshold_and_slot_math(self):
        for i in range(7):
            t = 10000 + i * 30
            r = self.snap(t, one=seat(34 + i, t, busy=45), off=seat(12, t, False))
        self.assertEqual((r['slots_total'], r['slots_used'], r['slots_free']), (40, 45, 0))
        self.assertEqual(r['remaining_seats'], .6)
        self.assertEqual(r['burn_per_hour'], 1.2)
        self.assertEqual(r['eta_seconds'], 1800)
        self.assertEqual(r['replenish_at'], t)
        self.assertEqual(r['status'], 'low')

    def test_membership_and_reset_changes(self):
        self.snap(1000, a=seat(20, 1000))
        self.snap(1060, a=seat(22, 1060, reset=600004), b=seat(85, 1060))
        self.snap(1120, a=seat(21, 1120), b=seat(87, 1120, False))
        r = self.snap(1180, a=seat(23, 1180), b=seat(92, 1180))
        self.assertEqual(r['burn_per_hour'], 1)
        r = self.snap(1240, a=seat(1, 1240, reset=1100000))
        self.assertEqual(r['burn_per_hour'], .75)
        self.assertEqual(r['remaining_seats'], .99)
        self.assertEqual(r['status'], 'ok')

    def test_idle_missing_gap_empty(self):
        for i in range(5):
            t = 1000 + i * 60
            r = self.snap(t, a=seat(70, t))
        self.assertEqual(r['status'], 'idle')
        self.assertEqual(self.snap(1270, a=seat(80, 600))['status'], 'incomplete')
        self.assertEqual(self.snap(1300, a=seat(None, 1300))['status'], 'incomplete')
        self.assertEqual(self.snap(1700, a=seat(80, 1700))['status'], 'warming')
        self.assertEqual(self.snap(1760, a=seat(80, 1760, False))['status'], 'empty')
        self.assertEqual(self.snap(1820)['status'], 'empty')

    def test_rolling_window_and_digest(self):
        for i in range(17):
            t = 10000 + i * 60
            r = self.snap(t, a=seat(1 if not i else 65 + i, t))
        self.assertEqual(r['window_seconds'], 900)
        self.assertEqual(r['burn_per_hour'], .6)
        with tempfile.TemporaryDirectory() as d, patch.object(digest, 'ROOT', Path(d)):
            self.assertFalse(digest.render(t)[1])
            (Path(d) / 'public').mkdir()
            f = Path(d) / 'public' / 'summary.json'
            f.write_text(json.dumps(r))
            body, urgent = digest.render(t)
            self.assertTrue(urgent)
            self.assertIn('请立即补号', body)
            self.assertIn('并发 5/40', body)
            self.assertFalse(digest.render(t + 101)[1])
            f.write_text('{')
            self.assertIn('采集待更新', digest.render(t)[0])


if __name__ == '__main__':
    unittest.main()
