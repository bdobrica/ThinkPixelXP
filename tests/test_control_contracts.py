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

    def test_serving_latency_receipt(self):
        semantic = json.loads((ROOT / "contracts/v1/semantic.schema.json").read_text())
        folder = ROOT / "contracts/control/v1"
        schema = json.loads((folder / "serving-latency.schema.json").read_text())
        cost_schema = json.loads((folder / "serving-latency-1.1.schema.json").read_text())
        outcome_schema = json.loads((folder / "serving-latency-1.2.schema.json").read_text())
        trace_schema = json.loads((folder / "serving-latency-1.3.schema.json").read_text())
        for release in (schema, cost_schema, outcome_schema, trace_schema):
            Draft202012Validator.check_schema(release)
        registry = Registry()
        for resource in (semantic, schema, cost_schema, outcome_schema, trace_schema):
            registry = registry.with_resource(resource["$id"], Resource.from_contents(resource))
        validator = Draft202012Validator({"$ref": schema["$id"] + "#/$defs/Receipt"}, registry=registry)
        receipt = json.loads((folder / "examples/serving-latency.json").read_text())
        validator.validate(receipt)
        validator.validate({**receipt, "duration_ms": 0})
        for invalid in (
            {**receipt, "execution_purpose": "shadow"},
            {**receipt, "duration_ms": -1},
            {**receipt, "duration_ms": 9007199254740992},
            {**receipt, "schema_version": "2.0.0"},
            {**receipt, "reply": "private runtime output"},
            {key: value for key, value in receipt.items() if key != "assignment_id"},
        ):
            self.assertFalse(validator.is_valid(invalid))

        cost_validator = Draft202012Validator({"$ref": cost_schema["$id"] + "#/$defs/Receipt"}, registry=registry)
        measured = json.loads((folder / "examples/serving-latency-1.1.json").read_text())
        cost_validator.validate(measured)
        cost_validator.validate({**measured, "cost_usd_micros": 0})
        self.assertFalse(validator.is_valid(measured))
        self.assertFalse(validator.is_valid({**measured, "schema_version": "1.0.0"}))
        self.assertFalse(cost_validator.is_valid(receipt))
        for cost in (None, -1, 0.1, "10", 9007199254740992):
            self.assertFalse(cost_validator.is_valid({**measured, "cost_usd_micros": cost}))

        summary_validator = Draft202012Validator({"$ref": cost_schema["$id"] + "#/$defs/Summary"}, registry=registry)
        duration = {"variant_id": "A", "measured_executions": 3, "mean_duration_ms": 400}
        summary = {"schema_version": "1.1.0", "arms": [duration]}
        summary_validator.validate(summary)
        cost = {"measured_executions": 2, "total_usd_micros": "18014398509481982"}
        summary_validator.validate({**summary, "arms": [{**duration, "cost": cost}]})
        self.assertFalse(summary_validator.is_valid(
            {**summary, "arms": [{**duration, "cost": {**cost, "total_usd_micros": 18014398509481982}}]}
        ))

        outcome_validator = Draft202012Validator(
            {"$ref": outcome_schema["$id"] + "#/$defs/Receipt"}, registry=registry
        )
        failed = json.loads((folder / "examples/serving-latency-1.2.json").read_text())
        outcome_validator.validate(failed)
        outcome_validator.validate({**failed, "outcome": "completed"})
        self.assertFalse(cost_validator.is_valid({**failed, "schema_version": "1.1.0"}))
        self.assertFalse(outcome_validator.is_valid(measured))
        for outcome in ("cancelled", "", None):
            self.assertFalse(outcome_validator.is_valid({**failed, "outcome": outcome}))
        self.assertFalse(outcome_validator.is_valid({**failed, "reply": "private runtime output"}))

        outcomes_validator = Draft202012Validator(
            {"$ref": outcome_schema["$id"] + "#/$defs/Summary"}, registry=registry
        )
        outcomes = {"schema_version": "1.2.0", "arms": []}
        outcomes_validator.validate(outcomes)
        arm = {"variant_id": "A", "completed": 0, "failed": 1}
        outcomes_validator.validate({**outcomes, "outcomes": [arm]})
        for invalid in ({**arm, "failed": 0}, {**arm, "completed": -1}, {**arm, "failed": "1"}):
            self.assertFalse(outcomes_validator.is_valid({**outcomes, "outcomes": [invalid]}))

        trace_validator = Draft202012Validator(
            {"$ref": trace_schema["$id"] + "#/$defs/Receipt"}, registry=registry
        )
        traced = json.loads((folder / "examples/serving-latency-1.3.json").read_text())
        trace_validator.validate(traced)
        trace = traced.pop("trace")
        trace_validator.validate(traced)
        self.assertFalse(outcome_validator.is_valid({**traced, "schema_version": "1.2.0", "trace": trace}))
        trace_validator.validate({key: value for key, value in traced.items() if key != "outcome"})
        for invalid in (None, {"trace_id": trace["trace_id"]}, {**trace, "span_id": "0" * 16},
                        {**trace, "trace_id": "0" * 32}, {**trace, "url": "https://example.test"}):
            self.assertFalse(trace_validator.is_valid({**traced, "trace": invalid}))

        page_validator = Draft202012Validator(
            {"$ref": trace_schema["$id"] + "#/$defs/Failures"}, registry=registry
        )
        failure = {"execution_id": traced["execution_id"]}
        page = {"schema_version": "1.3.0", "failures": [failure, {**failure, "trace": trace}]}
        page_validator.validate(page)
        self.assertFalse(page_validator.is_valid({**page, "failures": [failure] * 51}))

        execution_schema = json.loads((folder / "serving-executions.schema.json").read_text())
        Draft202012Validator.check_schema(execution_schema)
        execution_validator = Draft202012Validator(execution_schema, registry=registry)
        execution_page = json.loads((folder / "examples/serving-executions.json").read_text())
        execution_validator.validate(execution_page)
        execution_validator.validate({**execution_page, "executions": []})
        execution_validator.validate({**execution_page, "next_after": "serving-2"})
        for invalid in (
            page,
            {**execution_page, "schema_version": "1.3.0"},
            {**execution_page, "executions": [failure] * 51},
            {**execution_page, "executions": [{**failure, "trace": {"trace_id": trace["trace_id"]}}]},
            {**execution_page, "executions": [{**failure, "reply": "private runtime output"}]},
        ):
            self.assertFalse(execution_validator.is_valid(invalid))

    def test_iteration_evidence_projection(self):
        semantic = json.loads((ROOT / "contracts/v1/semantic.schema.json").read_text())
        schema = json.loads((ROOT / "contracts/control/v1/iteration-evidence.schema.json").read_text())
        Draft202012Validator.check_schema(schema)
        registry = Registry().with_resource(semantic["$id"], Resource.from_contents(semantic))
        validator = Draft202012Validator(schema, registry=registry)
        exposure = {"event_id": "exposure-1", "variant_id": "A", "execution_id": "execution-1",
                    "trace": {"trace_id": "a" * 32}}
        arm = {"variant_id": "A", "observed": 3, "assigned": 4,
               "observed_mean": {"numerator": "2", "denominator": "3"}}
        page = {"schema_version": "1.0.0", "projection_revision": 1, "exposure_traces": [exposure],
                "guardrail_metrics": [{"metric_id": "quality", "metric_version": 1, "kind": "binary",
                                       "name": "Quality", "arms": [arm]}]}
        validator.validate(page)
        self.assertFalse(validator.is_valid({**page, "exposure_traces": [exposure] * 51}))
        self.assertFalse(validator.is_valid({**page, "exposure_traces": [{**exposure, "subject": "private"}]}))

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
        root = "/v1/organizations/{organization_id}/projects/{project_id}/environments/{environment_id}"
        self.assertIn("get", api["paths"][root + "/iterations/{entity_id}/{version}/serving-latency"])
        self.assertIn("get", api["paths"][root + "/iterations/{entity_id}/{version}/serving-failures"])
        self.assertIn("get", api["paths"][root + "/iterations/{entity_id}/{version}/serving-executions"])
        self.assertIn("get", api["paths"][root + "/iterations/{entity_id}/{version}/audit"])
        self.assertIn("get", api["paths"][root + "/iterations/{entity_id}/{version}/evidence"])
        self.assertIn("post", api["paths"][root + "/serving-latency"])
        self.assertEqual(len(api["paths"]), 24)
        self.assertEqual(api["security"], [{"Bearer": []}])
