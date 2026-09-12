"""Synchronous, network-free reference implementation of xp-sha256-v1."""

from copy import deepcopy
from datetime import datetime, timezone
import hashlib
import re
from threading import RLock
from uuid import uuid4


UNITS = ("request", "user", "session", "workflow_instance")
PURPOSES = ("production", "shadow", "offline", "evaluation", "replay")
SCOPE_KEYS = ("organization_id", "project_id", "environment_id")


def _object(value, required, optional=()):
    if not isinstance(value, dict) or not set(required) <= value.keys() or value.keys() - set(required) - set(optional):
        raise ValueError("invalid object fields")


def _id(value):
    if not isinstance(value, str) or not re.fullmatch(r"[A-Za-z0-9][A-Za-z0-9._:-]{0,127}", value):
        raise ValueError("invalid ID")


def _integer(value, low=1, high=2147483647):
    if isinstance(value, bool) or not isinstance(value, (int, float)) or not low <= value <= high or int(value) != value:
        raise ValueError("invalid integer")


def _string(value):
    if not isinstance(value, str) or not value or any(0xD800 <= ord(c) <= 0xDFFF for c in value):
        raise ValueError("invalid string")


def _scope(value):
    _object(value, SCOPE_KEYS)
    for key in SCOPE_KEYS:
        _id(value[key])
    return tuple(value[key] for key in SCOPE_KEYS)


def _subject(value):
    _object(value, ("unit", "subject_id"))
    if value["unit"] not in UNITS:
        raise ValueError("invalid randomization unit")
    _id(value["subject_id"])


def _canonical(value):
    # Normalize integer-valued JSON numbers for cross-language object equality.
    if isinstance(value, float) and value.is_integer():
        value = int(value)
    if isinstance(value, dict):
        return {k: _canonical(v) for k, v in sorted(value.items())}
    if isinstance(value, list):
        return [_canonical(v) for v in value]
    return value


def validate_snapshot(snapshot):
    _object(snapshot, ("schema_version", "algorithm", "scope", "snapshot_id", "revision", "experiments"))
    if snapshot["schema_version"] != "1.0.0" or snapshot["algorithm"] != "xp-sha256-v1":
        raise ValueError("unsupported snapshot")
    _scope(snapshot["scope"])
    _id(snapshot["snapshot_id"])
    _integer(snapshot["revision"])
    if not isinstance(snapshot["experiments"], list):
        raise ValueError("invalid experiments")
    seen = set()
    for exp in snapshot["experiments"]:
        _object(exp, ("experiment_id", "experiment_version", "randomization_unit", "eligibility", "variants", "state", "traffic_basis_points"))
        _id(exp["experiment_id"])
        _integer(exp["experiment_version"])
        if exp["experiment_id"] in seen or exp["randomization_unit"] not in UNITS or exp["state"] not in ("running", "paused"):
            raise ValueError("invalid experiment")
        seen.add(exp["experiment_id"])
        _integer(exp["traffic_basis_points"], 0, 10000)
        artifact = exp["eligibility"]
        _object(artifact, ("digest", "media_type"), ("locator",))
        if not isinstance(artifact["digest"], str) or not re.fullmatch(r"sha256:[0-9a-f]{64}", artifact["digest"]):
            raise ValueError("invalid digest")
        _string(artifact["media_type"])
        if "locator" in artifact:
            _string(artifact["locator"])
        variants = exp["variants"]
        if not isinstance(variants, list) or len(variants) != 2:
            raise ValueError("expected two variants")
        for v in variants:
            _object(v, ("variant_id", "name", "pipeline", "allocation_weight"))
            _id(v["variant_id"])
            _string(v["name"])
            _integer(v["allocation_weight"], 1, 10000)
            _object(v["pipeline"], ("pipeline_id", "pipeline_version"))
            _id(v["pipeline"]["pipeline_id"])
            _integer(v["pipeline"]["pipeline_version"])
        if variants[0]["variant_id"] == variants[1]["variant_id"] or sum(v["allocation_weight"] for v in variants) != 10000:
            raise ValueError("invalid allocation")


def encode_fields(*fields):
    return b"".join(len(b).to_bytes(4, "big") + b for b in (s.encode("utf-8") for s in fields))


def bucket(digest):
    return int.from_bytes(digest[:4], "big") * 10000 // 4294967296


def hash_details(scope, experiment, subject):
    _scope(scope)
    _id(experiment["experiment_id"])
    _integer(experiment["experiment_version"])
    _subject(subject)
    salt_input = encode_fields("thinkpixel.xp.assignment.v1", *(scope[k] for k in SCOPE_KEYS), experiment["experiment_id"], str(int(experiment["experiment_version"])))
    salt = hashlib.sha256(salt_input).hexdigest()
    result = {"salt_input_hex": salt_input.hex(), "salt": salt}
    for domain in ("enrollment", "variant"):
        data = encode_fields(domain, salt, subject["unit"], subject["subject_id"])
        digest = hashlib.sha256(data).digest()
        result.update({domain + "_input_hex": data.hex(), domain + "_hash": digest.hex(), domain + "_bucket": bucket(digest)})
    return result


def variant_for_bucket(variants, value):
    _integer(value, 0, 9999)
    cumulative = 0
    for variant in sorted(variants, key=lambda v: v["variant_id"]):
        cumulative += variant["allocation_weight"]
        if value < cumulative:
            return deepcopy(variant)
    raise ValueError("invalid allocation")


class MemoryAssignmentStore:
    """Atomic in-process facts and workflow pins; not a durable ledger."""

    def __init__(self):
        self._facts, self._pins, self._ids = {}, {}, set()
        self._lock = RLock()

    def resolve(self, scope, experiment, subject, workflow_id, create):
        prefix = _scope(scope)
        fact_key = prefix + (experiment["experiment_id"], experiment["experiment_version"], subject["unit"], subject["subject_id"])
        pin_key = prefix + (workflow_id, experiment["experiment_id"])
        with self._lock:
            assignment = self._pins.get(pin_key) if workflow_id else None
            if assignment is not None and assignment["subject"] != subject:
                raise ValueError("workflow subject mismatch")
            if assignment is None:
                assignment = self._facts.get(fact_key)
            if assignment is None:
                result = create()
                if result["status"] != "assigned":
                    return result
                assignment = deepcopy(result["assignment"])
                id_key = prefix + (assignment["assignment_id"],)
                if id_key in self._ids:
                    raise ValueError("assignment ID reuse")
                self._ids.add(id_key)
                self._facts[fact_key] = assignment
            if workflow_id:
                self._pins[pin_key] = assignment
            return {"status": "assigned", "assignment": deepcopy(assignment)}


class DecisionClient:
    def __init__(self, scope, eligibility, store=None, clock=None, id_factory=None):
        _scope(scope)
        self._scope = deepcopy(scope)
        self._eligibility = eligibility
        self._store = store if store is not None else MemoryAssignmentStore()
        self._clock = clock or (lambda: datetime.now(timezone.utc).isoformat().replace("+00:00", "Z"))
        self._id = id_factory or (lambda: str(uuid4()))
        self._snapshot = None
        self._history, self._versions, self._snapshot_ids = {}, {}, set()
        self._lock = RLock()

    def refresh(self, candidate):
        try:
            candidate = deepcopy(candidate)
            validate_snapshot(candidate)
            with self._lock:
                if candidate["scope"] != self._scope:
                    return False
                current = self._snapshot
                if current and candidate["revision"] <= current["revision"]:
                    return _canonical(candidate) == _canonical(current)
                if candidate["snapshot_id"] in self._snapshot_ids:
                    return False
                history, versions = dict(self._history), dict(self._versions)
                for exp in candidate["experiments"]:
                    eid, version = exp["experiment_id"], exp["experiment_version"]
                    identity = _canonical({k: v for k, v in exp.items() if k not in ("state", "traffic_basis_points")})
                    identity["variants"] = sorted(identity["variants"], key=lambda v: v["variant_id"])
                    if version < versions.get(eid, 0) or (eid, version) in history and history[eid, version] != identity:
                        return False
                    history[eid, version], versions[eid] = identity, version
                self._history, self._versions = history, versions
                self._snapshot_ids.add(candidate["snapshot_id"])
                self._snapshot = candidate
                return True
        except (ValueError, TypeError, KeyError, OverflowError):
            return False

    def refresh_from(self, loader):
        try:
            return self.refresh(loader())
        except Exception:
            return False

    def decide(self, experiment_id, subject, execution_purpose="production", workflow_instance_id=None):
        _id(experiment_id)
        _subject(subject)
        subject = deepcopy(subject)
        if execution_purpose not in PURPOSES:
            raise ValueError("invalid purpose")
        if workflow_instance_id is not None:
            _id(workflow_instance_id)
        if subject["unit"] == "workflow_instance" and workflow_instance_id != subject["subject_id"]:
            raise ValueError("workflow identity required")
        if execution_purpose != "production":
            return {"status": "excluded_purpose"}
        with self._lock:
            snapshot = self._snapshot
        if snapshot is None:
            return {"status": "no_config"}
        exp = next((e for e in snapshot["experiments"] if e["experiment_id"] == experiment_id), None)
        if exp is None:
            return {"status": "not_configured"}
        if exp["state"] == "paused":
            return {"status": "paused"}

        def create():
            if subject["unit"] != exp["randomization_unit"]:
                raise ValueError("subject unit mismatch")
            try:
                eligible = self._eligibility(deepcopy(exp["eligibility"]), deepcopy(subject))
                if type(eligible) is not bool:
                    raise ValueError("eligibility must return a boolean")
            except Exception:
                return {"status": "eligibility_error"}
            if not eligible:
                return {"status": "ineligible"}
            details = hash_details(self._scope, exp, subject)
            if details["enrollment_bucket"] >= exp["traffic_basis_points"]:
                return {"status": "not_enrolled"}
            variant = variant_for_bucket(exp["variants"], details["variant_bucket"])
            aid, timestamp = self._id(), self._clock()
            _id(aid)
            if not isinstance(timestamp, str) or not re.fullmatch(r"\d{4}-\d{2}-\d{2}[Tt]\d{2}:\d{2}:\d{2}(?:\.\d+)?Z", timestamp):
                raise ValueError("invalid timestamp")
            datetime.fromisoformat(timestamp)
            return {"status": "assigned", "assignment": {
                "assignment_id": aid, "experiment_id": experiment_id,
                "experiment_version": exp["experiment_version"], "variant_id": variant["variant_id"],
                "subject": subject, "pipeline": variant["pipeline"],
                "config_snapshot_id": snapshot["snapshot_id"], "assigned_at": timestamp,
            }}

        try:
            return self._store.resolve(deepcopy(self._scope), deepcopy(exp), subject, workflow_instance_id, create)
        except Exception:
            return {"status": "state_error"}
