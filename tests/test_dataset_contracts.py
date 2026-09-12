import copy
import json
from pathlib import Path
import unittest

from jsonschema import Draft202012Validator, FormatChecker
from referencing import Registry, Resource

ROOT = Path(__file__).resolve().parents[1]


class DatasetContractTests(unittest.TestCase):
    def test_draft_scenario_and_snapshot_contracts(self):
        semantic = json.loads((ROOT / "contracts/v1/semantic.schema.json").read_text())
        schema = json.loads((ROOT / "contracts/datasets/v1/dataset.schema.json").read_text())
        Draft202012Validator.check_schema(schema)
        registry = Registry().with_resources([
            (semantic["$id"], Resource.from_contents(semantic)),
            (schema["$id"], Resource.from_contents(schema)),
        ])
        draft = json.loads((ROOT / "contracts/datasets/v1/draft.example.json").read_text())
        snapshot = copy.deepcopy(draft)
        snapshot["fixtures"] = [{"digest": draft["scenarios"][0]["initial_state"]["digest"], "bytes_base64": "e30="}]
        for kind, value in [("Draft", draft), ("Scenario", draft["scenarios"][0]), ("Snapshot", snapshot)]:
            validator = Draft202012Validator({"$ref": schema["$id"] + "#/$defs/" + kind}, registry=registry, format_checker=FormatChecker())
            validator.validate(value)
            for field in value:
                invalid = copy.deepcopy(value)
                del invalid[field]
                self.assertTrue(list(validator.iter_errors(invalid)), (kind, field))
            for field, bad in [("schema_version", "2.0.0"), ("unknown", True)]:
                self.assertTrue(list(validator.iter_errors({**value, field: bad})))

    def test_limits_and_provenance(self):
        semantic = json.loads((ROOT / "contracts/v1/semantic.schema.json").read_text())
        schema = json.loads((ROOT / "contracts/datasets/v1/dataset.schema.json").read_text())
        registry = Registry().with_resources([(doc["$id"], Resource.from_contents(doc)) for doc in (semantic, schema)])
        validator = Draft202012Validator({"$ref": schema["$id"] + "#/$defs/Scenario"}, registry=registry, format_checker=FormatChecker())
        scenario = json.loads((ROOT / "contracts/datasets/v1/draft.example.json").read_text())["scenarios"][0]
        for field, bad in [("trial_count", 0), ("trial_count", 1001), ("max_turns", -1), ("max_tool_calls", 0.5), ("max_cost", {"currency": "USD", "micros": 0.1}), ("provenance", {})]:
            self.assertTrue(list(validator.iter_errors({**scenario, field: bad})))
        validator.validate({**scenario, "max_turns": 0, "max_tool_calls": 0, "max_cost": {"currency": "USD", "micros": 0}})
