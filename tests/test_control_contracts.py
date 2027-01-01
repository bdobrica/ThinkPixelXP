import json
from pathlib import Path
import unittest

from jsonschema import Draft202012Validator, FormatChecker
from referencing import Registry, Resource

ROOT = Path(__file__).resolve().parents[1]


class ControlContractTests(unittest.TestCase):
    def test_metadata_and_operational_schema(self):
        semantic = json.loads((ROOT / "contracts/v1/semantic.schema.json").read_text())
        control = json.loads((ROOT / "contracts/control/v1/control.schema.json").read_text())
        Draft202012Validator.check_schema(control)
        registry = Registry().with_resource(semantic["$id"], Resource.from_contents(semantic))
        validator = Draft202012Validator(control, registry=registry, format_checker=FormatChecker())
        state = {"schema_version": "1.0.0", "experiment_version": 1, "state": "running", "traffic_basis_points": 1000}
        dataset = {
            "schema_version": "1.0.0", "scope": {"organization_id": "org", "project_id": "project", "environment_id": "test"},
            "dataset_id": "dataset", "dataset_version": 1, "name": "Synthetic scenarios",
            "snapshot": {"digest": "sha256:" + "a" * 64, "media_type": "application/json"},
            "published_at": "2026-09-12T10:00:00Z",
        }
        for value in (state, dataset):
            validator.validate(value)
            for field in value:
                invalid = dict(value)
                del invalid[field]
                self.assertTrue(list(validator.iter_errors(invalid)), field)
            self.assertTrue(list(validator.iter_errors({**value, "schema_version": "2.0.0"})))
            self.assertTrue(list(validator.iter_errors({**value, "unknown": True})))
        self.assertTrue(list(validator.iter_errors({**state, "traffic_basis_points": 10001})))
        self.assertTrue(list(validator.iter_errors({**state, "experiment_version": 0})))

    def test_openapi_reference_integrity(self):
        path = ROOT / "contracts/control/v1/openapi.json"
        api = json.loads(path.read_text())
        self.assertEqual(api["openapi"], "3.1.0")
        self.assertEqual(api["info"]["version"], "1.0.0")

        def check(node):
            if isinstance(node, dict):
                if "$ref" in node:
                    file, _, fragment = node["$ref"].partition("#")
                    target = json.loads((path.parent / file).read_text()) if file else api
                    for part in fragment.strip("/").split("/") if fragment else []:
                        target = target[part.replace("~1", "/").replace("~0", "~")]
                for child in node.values():
                    check(child)
            elif isinstance(node, list):
                for child in node:
                    check(child)

        check(api)
        self.assertEqual(len(api["paths"]), 18)
        self.assertEqual(api["security"], [{"Bearer": []}])
