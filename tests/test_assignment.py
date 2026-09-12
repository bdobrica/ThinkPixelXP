"""Golden and lifecycle conformance across independent Python, Node, and Go SDKs."""

from copy import deepcopy
from concurrent.futures import ThreadPoolExecutor
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest

from jsonschema import Draft202012Validator, FormatChecker
from referencing import Registry, Resource

ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT / "sdk/python"))
from thinkpixel_xp import DecisionClient, MemoryAssignmentStore, hash_details, bucket, variant_for_bucket

BASE = json.loads((ROOT / "contracts/assignment/v1/snapshot.example.json").read_text())
VECTORS = json.loads((ROOT / "contracts/assignment/v1/vectors.json").read_text())
SEMANTIC = json.loads((ROOT / "contracts/v1/semantic.schema.json").read_text())
SCHEMA = json.loads((ROOT / "contracts/assignment/v1/snapshot.schema.json").read_text())
REGISTRY = Registry().with_resource(SEMANTIC["$id"], Resource.from_contents(SEMANTIC))
VALIDATOR = Draft202012Validator(SCHEMA, registry=REGISTRY, format_checker=FormatChecker())
TIME = "2026-09-12T10:00:00Z"


def snapshot(revision=1, **changes):
    value = deepcopy(BASE)
    value.update(revision=revision, snapshot_id=f"snapshot-{revision}")
    value["experiments"][0].update(changes)
    return value


def refresh(value):
    return {"op": "refresh", "snapshot": value}


def decide(sid="subject-001", unit="user", **kwargs):
    return {"op": "decide", "experiment_id": "support-ab", "subject": {"unit": unit, "subject_id": sid}, **kwargs}


def python_driver(actions):
    store = MemoryAssignmentStore()
    mode, counter, last = "true", 0, None

    def eligibility(artifact, subject):
        if mode == "error":
            raise RuntimeError("fixture")
        return "true" if mode == "nonboolean" else mode == "true"

    def aid():
        nonlocal counter
        counter += 1
        return f"assignment-{counter}"

    def reset():
        return DecisionClient(BASE["scope"], eligibility, store, lambda: TIME, aid)

    client = reset()
    results = []
    for action in actions:
        a = deepcopy(action)
        try:
            op = a["op"]
            if op == "refresh":
                result = client.refresh(a["snapshot"])
            elif op == "outage":
                result = client.refresh_from(lambda: (_ for _ in ()).throw(RuntimeError("offline")))
            elif op == "restart":
                client, result = reset(), True
            elif op == "eligibility":
                mode, result = a["mode"], True
            elif op == "mutate":
                if last and "assignment" in last:
                    last["assignment"]["variant_id"] = "tampered"
                result = True
            elif op == "decide":
                last = client.decide(a["experiment_id"], a["subject"], a.get("purpose", "production"), a.get("workflow_instance_id"))
                result = deepcopy(last)
            elif op == "hash":
                result = hash_details(a["scope"], a["experiment"], a["subject"])
            elif op == "bucket":
                result = bucket(bytes.fromhex(a["digest"]))
            elif op == "variant":
                result = variant_for_bucket(a["variants"], a["bucket"])["variant_id"]
            else:
                raise ValueError("unknown operation")
        except (ValueError, TypeError):
            result = {"error": "invalid_input"}
        results.append(result)
    return results


class AssignmentTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.temp = tempfile.TemporaryDirectory(prefix="xp-assignment-tests-")
        cls.addClassCleanup(cls.temp.cleanup)
        cls.go_driver = str(Path(cls.temp.name) / "assignment-driver")
        subprocess.run([os.environ.get("GO", "go"), "build", "-o", cls.go_driver, "./tests/assignmentdriver"], cwd=ROOT, check=True)

    def run_all(self, actions):
        expected = python_driver(actions)
        payload = json.dumps({"scope": BASE["scope"], "actions": actions})
        for command in (["node", str(ROOT / "tests/assignment_node_driver.mjs")], [self.go_driver]):
            with self.subTest(sdk=command[0]):
                result = subprocess.run(command, input=payload, text=True, capture_output=True, check=True, cwd=ROOT)
                self.assertEqual(json.loads(result.stdout), expected)
        for result in expected:
            if isinstance(result, dict) and result.get("status") == "assigned":
                validator = Draft202012Validator({"$ref": SEMANTIC["$id"] + "#/$defs/Assignment"}, registry=REGISTRY, format_checker=FormatChecker())
                validator.validate(result["assignment"])
        return expected

    def test_golden_vectors_and_exact_boundaries(self):
        actions, expected = [], []
        for case in VECTORS["cases"]:
            actions.append({"op": "hash", **{k: case[k] for k in ("scope", "experiment", "subject")}})
            expected.append(case["expected"])
            actions.append({"op": "variant", "variants": case["variants"], "bucket": case["expected"]["variant_bucket"]})
            expected.append(case["variant_id"])
        for prefix, answer in (("00000000", 0), ("ffffffff", 9999), ("7fffffff", 4999), ("80000000", 5000)):
            actions.append({"op": "bucket", "digest": prefix + "00" * 28})
            expected.append(answer)
        for weight in (1, 5000, 9999):
            variants = deepcopy(BASE["experiments"][0]["variants"])
            variants[0]["allocation_weight"], variants[1]["allocation_weight"] = 10000 - weight, weight
            for value in (0, weight - 1, weight, 9999):
                actions.append({"op": "variant", "variants": variants, "bucket": value})
                expected.append("A" if value < weight else "B")
        self.assertEqual(self.run_all(actions), expected)

    def test_snapshot_schema_and_strict_rejection(self):
        Draft202012Validator.check_schema(SCHEMA)
        VALIDATOR.validate(BASE)
        invalid = []
        paths = [[], ["scope"], ["experiments", 0], ["experiments", 0, "eligibility"],
                 ["experiments", 0, "variants", 0], ["experiments", 0, "variants", 0, "pipeline"]]
        for path in paths:
            target = BASE
            for key in path:
                target = target[key]
            for field in list(target) + ["unknown"]:
                changed = deepcopy(BASE)
                node = changed
                for key in path:
                    node = node[key]
                if field == "unknown":
                    node[field] = True
                else:
                    del node[field]
                invalid.append(changed)
        for path, value in ((["schema_version"], "2.0.0"), (["algorithm"], "other"), (["revision"], True),
                            (["revision"], 1.2), (["revision"], 2147483648), (["scope"], None),
                            (["experiments", 0, "traffic_basis_points"], -1),
                            (["experiments", 0, "traffic_basis_points"], 10001),
                            (["experiments", 0, "variants", 0, "allocation_weight"], 0),
                            (["experiments", 0, "eligibility", "digest"], "latest"),
                            (["experiments", 0, "eligibility", "locator"], None),
                            (["experiments", 0, "randomization_unit"], "trace"),
                            (["experiments", 0, "state"], "deleted")):
            changed = deepcopy(BASE)
            node = changed
            for key in path[:-1]:
                node = node[key]
            node[path[-1]] = value
            invalid.append(changed)
        for value in invalid:
            self.assertTrue(list(VALIDATOR.iter_errors(value)))
        bad_sum = snapshot()
        bad_sum["experiments"][0]["variants"][0]["allocation_weight"] = 4999
        duplicate = snapshot()
        duplicate["experiments"].append(deepcopy(duplicate["experiments"][0]))
        same_variant = snapshot()
        same_variant["experiments"][0]["variants"][0]["variant_id"] = "A"
        invalid.extend((bad_sum, duplicate, same_variant))
        self.assertEqual(self.run_all([refresh(v) for v in invalid]), [False] * len(invalid))

    def test_enrollment_threshold_and_retained_facts(self):
        b = hash_details(BASE["scope"], BASE["experiments"][0], decide()["subject"])["enrollment_bucket"]
        out = self.run_all([
            decide(), refresh(snapshot(traffic_basis_points=b)), decide(),
            refresh(snapshot(2, traffic_basis_points=b + 1)), decide(),
            {"op": "mutate"}, refresh(snapshot(3, traffic_basis_points=0)),
            {"op": "eligibility", "mode": "false"}, decide(), decide("new-subject"),
            {"op": "eligibility", "mode": "true"}, decide("new-subject"),
        ])
        self.assertEqual(out[0], {"status": "no_config"})
        self.assertEqual(out[2], {"status": "not_enrolled"})
        self.assertEqual(out[4]["status"], "assigned")
        self.assertEqual(out[4], out[8])
        self.assertEqual(out[9], {"status": "ineligible"})
        self.assertEqual(out[11], {"status": "not_enrolled"})

    def test_unicode_display_text_and_integer_json_numbers(self):
        valid = snapshot()
        valid["revision"] = 1.0
        valid["experiments"][0]["variants"][0]["name"] = "Candidate 🌱"
        valid["experiments"][0]["traffic_basis_points"] = 10000.0
        invalid = snapshot()
        invalid["experiments"][0]["variants"][0]["name"] = "bad\ud800"
        out = self.run_all([refresh(invalid), refresh(valid), decide()])
        self.assertEqual(out[:2], [False, True])
        self.assertEqual(out[2]["status"], "assigned")

    def test_pause_outage_resume_and_lkg(self):
        foreign = snapshot(2)
        foreign["scope"]["project_id"] = "foreign"
        tampered = snapshot(2)
        tampered["experiments"][0]["variants"][0]["pipeline"]["pipeline_version"] = 3
        out = self.run_all([
            refresh(BASE), decide(), {"op": "outage"}, refresh(foreign), refresh(tampered), decide(),
            refresh(snapshot(2, state="paused")), decide(), {"op": "outage"}, decide(),
            refresh(snapshot(3)), decide(), refresh(BASE), refresh(snapshot(3)),
            refresh(snapshot(3, state="paused")),
        ])
        self.assertEqual(out[2:5], [False, False, False])
        self.assertEqual(out[1], out[5])
        self.assertEqual(out[7], {"status": "paused"})
        self.assertEqual(out[9], {"status": "paused"})
        self.assertEqual(out[1], out[11])
        self.assertEqual(out[12:], [False, True, False])

    def test_workflow_pins_across_iteration_and_restart(self):
        pinned = decide(workflow_instance_id="workflow-1")
        second = snapshot(2, experiment_version=2, randomization_unit="request")
        out = self.run_all([
            refresh(BASE), pinned, refresh(second), pinned,
            decide("different", workflow_instance_id="workflow-1"),
            decide("request-1", "request", workflow_instance_id="workflow-2"),
            {"op": "restart"}, pinned, refresh(second), pinned,
        ])
        self.assertEqual(out[1], out[3])
        self.assertEqual(out[4], {"status": "state_error"})
        self.assertEqual(out[5]["assignment"]["experiment_version"], 2)
        self.assertEqual(out[7], {"status": "no_config"})
        self.assertEqual(out[1], out[9])

    def test_observed_history_and_snapshot_id_reuse(self):
        removed = snapshot(3)
        removed["experiments"] = []
        reused = snapshot(4, experiment_version=2)
        reused["snapshot_id"] = "snapshot-2"
        reordered = snapshot(4, experiment_version=2)
        reordered["experiments"][0]["variants"].reverse()
        out = self.run_all([refresh(BASE), refresh(snapshot(2, experiment_version=2)), refresh(removed),
                            decide(), refresh(snapshot(4)), refresh(reused), refresh(reordered), decide()])
        self.assertEqual(out[:7], [True, True, True, {"status": "not_configured"}, False, False, True])
        self.assertEqual(out[7]["assignment"]["experiment_version"], 2)

    def test_every_unit_and_purpose(self):
        for unit in ("request", "user", "session", "workflow_instance"):
            kwargs = {"workflow_instance_id": "subject-001"} if unit == "workflow_instance" else {}
            actions = [refresh(snapshot(randomization_unit=unit)), decide(unit=unit, **kwargs)]
            actions.extend(decide(unit=unit, purpose=p, **kwargs) for p in ("offline", "shadow", "evaluation", "replay"))
            out = self.run_all(actions)
            self.assertEqual(out[1]["assignment"]["subject"]["unit"], unit)
            self.assertEqual(out[2:], [{"status": "excluded_purpose"}] * 4)

    def test_bad_eligibility_and_invalid_identity(self):
        out = self.run_all([
            refresh(BASE), {"op": "eligibility", "mode": "error"}, decide(),
            {"op": "eligibility", "mode": "nonboolean"}, decide(),
            {"op": "eligibility", "mode": "true"}, decide(),
            decide("é"), decide("bad\n"), decide(unit="workflow_instance"),
            decide(purpose="judge"), decide("subject-2", unit="session"),
        ])
        self.assertEqual(out[2], {"status": "eligibility_error"})
        self.assertEqual(out[4], {"status": "eligibility_error"})
        self.assertEqual(out[6]["status"], "assigned")
        self.assertEqual(out[7:11], [{"error": "invalid_input"}] * 4)
        self.assertEqual(out[11], {"status": "state_error"})

    def test_ramp_monotonicity_population(self):
        actions = []
        for revision, traffic in enumerate((0, 1000, 5000, 10000, 0), 1):
            actions.append(refresh(snapshot(revision, traffic_basis_points=traffic)))
            actions.extend(decide(f"user-{i}") for i in range(200))
        out = self.run_all(actions)
        previous = {}
        for phase in range(5):
            results = out[phase * 201 + 1:(phase + 1) * 201]
            assigned = {i: result for i, result in enumerate(results) if result["status"] == "assigned"}
            for i, result in previous.items():
                self.assertEqual(assigned[i], result)
            if phase == 0:
                self.assertEqual(len(assigned), 0)
            if phase >= 3:
                self.assertEqual(len(assigned), 200)
            previous = assigned

    def test_python_store_atomicity_and_copy_isolation(self):
        client = DecisionClient(BASE["scope"], lambda *_: True)
        candidate = deepcopy(BASE)
        self.assertTrue(client.refresh(candidate))
        candidate["experiments"][0]["state"] = "paused"
        with ThreadPoolExecutor(max_workers=8) as pool:
            values = list(pool.map(lambda _: client.decide("support-ab", decide()["subject"]), range(100)))
        self.assertTrue(all(v == values[0] for v in values))
        values[0]["assignment"]["variant_id"] = "tampered"
        self.assertNotEqual(client.decide("support-ab", decide()["subject"])["assignment"]["variant_id"], "tampered")


if __name__ == "__main__":
    unittest.main()
