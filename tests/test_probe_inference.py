import importlib.util
import json
import math
import sys
import tempfile
import unittest
from decimal import Decimal
from pathlib import Path

SCRIPT = Path(__file__).resolve().parents[1] / "scripts" / "probe_inference.py"
spec = importlib.util.spec_from_file_location("probe_inference", SCRIPT)
probe = importlib.util.module_from_spec(spec)
sys.modules[spec.name] = probe
spec.loader.exec_module(probe)


class AudioValidationTest(unittest.TestCase):
    def test_reports_duration_and_peak_for_nonempty_finite_audio(self):
        self.assertEqual(
            probe.summarize_audio([0.0, -0.5, 0.25, 0.0], 4),
            {
                "sample_count": 4,
                "sample_rate": 4,
                "duration_seconds": 1.0,
                "peak_absolute": 0.5,
                "finite": True,
            },
        )

    def test_measurements_from_numeric_samples_are_json_serializable(self):
        facts = probe.summarize_audio([Decimal("0.5")], 24000)
        self.assertEqual(json.loads(json.dumps(facts))["peak_absolute"], 0.5)

    def test_rejects_empty_or_nonfinite_audio(self):
        for samples in ([], [math.nan], [math.inf]):
            with self.subTest(samples=samples), self.assertRaises(ValueError):
                probe.summarize_audio(samples, 24000)

    def test_rejects_invalid_sample_rate(self):
        with self.assertRaises(ValueError):
            probe.summarize_audio([0.1], 0)


class ReportTest(unittest.TestCase):
    def test_persists_measurements_as_readable_json(self):
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / "report.json"
            probe.write_report(path, {"runs": [{"name": "small-40", "seconds": 1.25}]})
            self.assertEqual(
                json.loads(path.read_text()),
                {"runs": [{"name": "small-40", "seconds": 1.25}]},
            )


if __name__ == "__main__":
    unittest.main()
