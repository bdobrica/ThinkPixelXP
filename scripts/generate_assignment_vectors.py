"""Generate golden vectors independently of SDK code; --check detects drift."""

import argparse
import hashlib
import json
from pathlib import Path
import struct

ROOT = Path(__file__).resolve().parents[1]
OUT = ROOT / "contracts/assignment/v1/vectors.json"


def frame(*parts):
    chunks = []
    for part in parts:
        encoded = part.encode("utf-8")
        chunks.extend((struct.pack(">I", len(encoded)), encoded))
    return b"".join(chunks)


def generate():
    cases = []
    for index, unit in enumerate(("request", "user", "session", "workflow_instance") * 3):
        scope = {"organization_id": "org-demo", "project_id": "project-demo", "environment_id": "test"}
        if index == 4:
            scope["organization_id"] = "other-org"
        if index == 5:
            scope["project_id"] = "other-project"
        if index == 6:
            scope["environment_id"] = "production"
        experiment_id = "support-ab" if index < 8 else "exp:a.b_c-d"
        version = 1 if index < 7 else 2147483647
        subject = {"unit": unit, "subject_id": "subject-001" if index < 8 else "X" * 128}
        weight = (5000, 1, 9999)[index // 4]
        variants = [
            {"variant_id": "B", "name": "Candidate", "pipeline": {"pipeline_id": "support", "pipeline_version": 2}, "allocation_weight": 10000 - weight},
            {"variant_id": "A", "name": "Control", "pipeline": {"pipeline_id": "support", "pipeline_version": 1}, "allocation_weight": weight},
        ]
        experiment = {"experiment_id": experiment_id, "experiment_version": version}
        salt_input = frame("thinkpixel.xp.assignment.v1", *scope.values(), experiment_id, str(version))
        salt = hashlib.sha256(salt_input).hexdigest()
        expected = {"salt_input_hex": salt_input.hex(), "salt": salt}
        for domain in ("enrollment", "variant"):
            data = frame(domain, salt, unit, subject["subject_id"])
            digest = hashlib.sha256(data).digest()
            n = struct.unpack(">I", digest[:4])[0]
            expected.update({domain + "_input_hex": data.hex(), domain + "_hash": digest.hex(), domain + "_bucket": (n * 10000) >> 32})
        cases.append({"name": f"case-{index}-{unit}", "scope": scope, "experiment": experiment, "subject": subject, "variants": variants, "expected": expected, "variant_id": "A" if expected["variant_bucket"] < weight else "B"})
    return {"algorithm": "xp-sha256-v1", "cases": cases}


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--check", action="store_true")
    args = parser.parse_args()
    content = json.dumps(generate(), indent=2) + "\n"
    if args.check:
        if OUT.read_text() != content:
            raise SystemExit("Assignment vectors drifted; regenerate and review.")
    else:
        OUT.write_text(content)
