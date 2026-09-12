import copy
import json
from pathlib import Path
import unittest

from jsonschema import Draft202012Validator, FormatChecker
from referencing import Registry, Resource

ROOT = Path(__file__).resolve().parents[1]


class LedgerContractTests(unittest.TestCase):
    def test_projection_and_measurements(self):
        semantic = json.loads((ROOT / "contracts/v1/semantic.schema.json").read_text())
        schema = json.loads((ROOT / "contracts/ledger/v1/projection.schema.json").read_text())
        Draft202012Validator.check_schema(schema)
        registry = Registry().with_resource(semantic["$id"], Resource.from_contents(semantic))
        validator = Draft202012Validator(schema, registry=registry, format_checker=FormatChecker())
        assignment = json.loads((ROOT / "contracts/v1/examples/assignment.json").read_text())
        payload = assignment["payload"]
        unit = {
            "experiment_id": payload["experiment_id"], "experiment_version": 1,
            "assignment_id": payload["assignment_id"], "subject": payload["subject"],
            "variant_id": "A", "assigned_at": payload["assigned_at"], "weight": 1,
            "exposure_event_ids": [], "deviation_event_ids": [],
            "measurements": [{"metric_id": "metric", "metric_version": 1, "state": "observed",
                              "number": {"numerator": "1", "denominator": "3"}, "event_ids": ["outcome"]}],
        }
        projection = {
            "schema_version": "1.0.0", "scope": assignment["scope"], "revision": 1,
            "source_digest": "sha256:" + "a" * 64, "references": [], "units": [unit],
            "facts": [{"event_id": assignment["event_id"], "kind": "assignment", "state": "valid",
                       "envelope": assignment, "received_at": "2026-09-13T10:00:00Z"}],
        }
        validator.validate(projection)
        for field in projection:
            changed = copy.deepcopy(projection)
            del changed[field]
            self.assertTrue(list(validator.iter_errors(changed)), field)
        for change in ({"schema_version": "2.0.0"}, {"unexpected": True}):
            self.assertTrue(list(validator.iter_errors({**projection, **change})))
        for path, value in [(("units", 0, "weight"), 2),
                            (("units", 0, "measurements", 0, "number", "denominator"), "0"),
                            (("units", 0, "measurements", 0, "state"), "pending")]:
            changed = copy.deepcopy(projection)
            target = changed
            for key in path[:-1]:
                target = target[key]
            target[path[-1]] = value
            self.assertTrue(list(validator.iter_errors(changed)))

    def test_source_mapping_is_explicit_and_versioned(self):
        schema = json.loads((ROOT / "contracts/ledger/v1/source-mapping.schema.json").read_text())
        Draft202012Validator.check_schema(schema)
        validator = Draft202012Validator(schema)
        identity = {"schema_version": "1.0.0", "input_kind": "number", "operation": "identity"}
        equals = {**identity, "operation": "equals", "equals": 1}
        validator.validate(identity)
        validator.validate(equals)
        for invalid in ({**identity, "equals": 1}, {**equals, "operation": "truthy"},
                        {**identity, "schema_version": "2.0.0"}, {**identity, "input_kind": "string"}):
            self.assertTrue(list(validator.iter_errors(invalid)))


if __name__ == "__main__":
    unittest.main()
