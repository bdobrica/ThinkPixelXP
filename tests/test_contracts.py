"""Portable fixtures and structural conformance for the published v1 contract.

Stateful publication/ingestion constraints are specified in docs/contracts/semantics.md;
these tests do not stand in for a future ledger or SDK implementation.
"""

import copy
import json
from pathlib import Path
import unittest

from jsonschema import Draft202012Validator, FormatChecker


ROOT = Path(__file__).resolve().parents[1]
SCHEMA = json.loads((ROOT / "contracts/v1/semantic.schema.json").read_text())
EXAMPLES = {
    path.stem: json.loads(path.read_text())
    for path in (ROOT / "contracts/v1/examples").glob("*.json")
}
VALIDATOR = Draft202012Validator(SCHEMA, format_checker=FormatChecker())


class ContractTests(unittest.TestCase):
    def reject(self, name, path, value=None, remove=False):
        instance = copy.deepcopy(EXAMPLES[name])
        target = instance
        for key in path[:-1]:
            target = target[key]
        if remove:
            del target[path[-1]]
        else:
            target[path[-1]] = value
        self.assertTrue(list(VALIDATOR.iter_errors(instance)), (name, path, value))

    def test_schema_and_examples(self):
        Draft202012Validator.check_schema(SCHEMA)
        self.assertEqual(len(EXAMPLES), 14)
        for name, instance in EXAMPLES.items():
            with self.subTest(name=name):
                VALIDATOR.validate(instance)

    def test_required_root_fields_and_closed_objects(self):
        for name in EXAMPLES:
            for field in ("schema_version", "scope"):
                with self.subTest(name=name, field=field):
                    self.reject(name, [field], remove=True)
            self.reject(name, ["unexpected"], True)
            self.reject(name, ["schema_version"], "2.0.0")
            self.reject(name, ["scope", "project_id"], remove=True)
            self.reject(name, ["scope", "organization_id"], "contains spaces")

    def test_artifacts_and_versions(self):
        for digest in ("latest", "sha256:abc", "sha256:" + "A" * 64):
            self.reject("pipeline", ["components", 0, "artifact", "digest"], digest)
        for version in (0, -1, "1", 1.5):
            self.reject("pipeline", ["pipeline_version"], version)
        self.reject("pipeline", ["components"], [])
        self.reject("pipeline", ["published_at"], "2026-02-30T10:00:00Z")
        self.reject("pipeline", ["published_at"], "2026-09-12T10:00:00+02:00")

    def test_assignment_and_event_discrimination(self):
        for field in ("event_id", "occurred_at", "producer_id", "execution_purpose"):
            self.reject("assignment", [field], remove=True)
        for field in ("assignment_id", "subject", "variant_id", "pipeline", "config_snapshot_id"):
            self.reject("assignment", ["payload", field], remove=True)
        self.reject("assignment", ["payload", "subject", "unit"], "trace")
        self.reject("assignment", ["event_type"], "exposure")
        self.reject("assignment", ["execution_purpose"], "judge")
        self.reject("iteration", ["variants"], EXAMPLES["iteration"]["variants"][:1])
        self.reject("iteration", ["variants", 0, "allocation_weight"], 0)

    def test_scopes_and_purposes(self):
        for unit in ("request", "user", "session", "workflow_instance"):
            instance = copy.deepcopy(EXAMPLES["assignment"])
            instance["payload"]["subject"]["unit"] = unit
            if unit == "workflow_instance":
                instance["workflow_instance_id"] = instance["payload"]["subject"]["subject_id"]
            VALIDATOR.validate(instance)
        for purpose in ("production", "shadow", "offline", "evaluation", "replay"):
            instance = copy.deepcopy(EXAMPLES["assignment"])
            instance["execution_purpose"] = purpose
            VALIDATOR.validate(instance)

    def test_trace_is_optional_but_well_formed(self):
        VALIDATOR.validate(EXAMPLES["outcome"])
        for trace in ({"span_id": "1" * 16}, {"trace_id": "0" * 32},
                      {"trace_id": "A" * 32}, {"trace_id": "1" * 16},
                      {"trace_id": "1" * 32, "span_id": "0" * 16}):
            self.reject("outcome", ["trace"], trace)

    def test_feedback_and_outcomes(self):
        self.reject("feedback", ["payload", "value"], 0)
        self.reject("feedback", ["payload", "value"], True)
        self.reject("outcome", ["payload", "value"], "true")
        self.reject("outcome", ["payload", "value"], None)
        numeric = copy.deepcopy(EXAMPLES["feedback"])
        numeric["payload"].update(kind="numeric", value=4.5)
        VALIDATOR.validate(numeric)

    def test_measurement_provenance(self):
        for field in ("judge_model", "judge_prompt", "rubric"):
            self.reject("model-evaluator", [field], remove=True)
            self.reject("evaluator", [field], EXAMPLES["model-evaluator"][field])
        self.reject("metric", ["aggregation"], "mean")
        self.reject("metric", ["analysis_unit"], "span")
        self.reject("metric", ["window_seconds"], 0)
        for source in ("feedback", "evaluation"):
            self.reject("metric", ["source"], source)
            instance = copy.deepcopy(EXAMPLES["metric"])
            instance.update(source=source, source_configuration=EXAMPLES["evaluator"]["configuration"])
            if source == "evaluation":
                instance.update(source_key="state-check", evaluator={"evaluator_id": "state-check", "evaluator_version": 1})
            VALIDATOR.validate(instance)
        self.reject("evaluation", ["execution_purpose"], "production")
        self.reject("evaluation", ["payload", "evaluator", "evaluator_version"], remove=True)
        self.reject("evaluation", ["payload", "score"], remove=True)
        self.reject("evaluation", ["payload", "failure_code"], "error")
        for field in ("scenario_id", "dataset", "trial_index"):
            self.reject("evaluation", ["payload", "target", field], remove=True)
        for status in ("failed", "replay_diverged"):
            self.reject("evaluation", ["payload", "status"], status)
            instance = copy.deepcopy(EXAMPLES["evaluation"])
            instance["payload"].update(status=status, failure_code="unsupported_branch")
            del instance["payload"]["score"]
            VALIDATOR.validate(instance)

    def test_fixture_reference_integrity(self):
        """Keep the published example story coherent across immutable references."""
        iteration = EXAMPLES["iteration"]
        pipelines = {
            (EXAMPLES[name]["pipeline_id"], EXAMPLES[name]["pipeline_version"])
            for name in ("pipeline", "pipeline-candidate")
        }
        self.assertEqual(sum(v["allocation_weight"] for v in iteration["variants"]), 10000)
        self.assertEqual(len({v["variant_id"] for v in iteration["variants"]}), 2)
        for variant in iteration["variants"]:
            p = variant["pipeline"]
            self.assertIn((p["pipeline_id"], p["pipeline_version"]), pipelines)
        assignment = EXAMPLES["assignment"]["payload"]
        self.assertEqual(assignment["subject"]["unit"], iteration["randomization_unit"])
        self.assertEqual(assignment["pipeline"], iteration["variants"][0]["pipeline"])
        self.assertEqual(EXAMPLES["metric"]["analysis_unit"], iteration["randomization_unit"])
        for name in ("exposure", "feedback", "outcome"):
            self.assertEqual(EXAMPLES[name]["payload"]["assignment_id"], assignment["assignment_id"])
        self.assertEqual(EXAMPLES["outcome"]["payload"]["metric"], iteration["primary_metric"])


if __name__ == "__main__":
    unittest.main()
