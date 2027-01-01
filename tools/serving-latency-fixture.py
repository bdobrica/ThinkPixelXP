"""Disposable publication and protected runtime fixture for the serving telemetry guide."""

from functools import partial
from hashlib import sha256
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
import os
from pathlib import Path
import secrets
import socket
import subprocess
import sys
import threading
import time
from urllib.error import HTTPError
from urllib.parse import parse_qs, urlsplit
from urllib.request import Request, urlopen

ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT / "sdk/python"))
from thinkpixel_xp import hash_details, variant_for_bucket

SCOPE = {"organization_id": "org-demo", "project_id": "project-demo", "environment_id": "test"}
EXPERIMENT = "support-ab"
VERSION = "1.0.0"


def encode(value):
    return json.dumps(value).encode()


def request(url, token, body=None, method=None):
    req = Request(url, data=encode(body) if body is not None else None, method=method,
                  headers={"Authorization": f"Bearer {token}", "Content-Type": "application/json"})
    with urlopen(req, timeout=5) as response:
        return response.read(), response.headers


def prepare(directory):
    credentials = []
    for actor, permissions in [
        ("publisher", {"write": True}), ("reader", {}), ("latency-writer", {"serving_latency_write": True}),
    ]:
        token = secrets.token_hex(32)
        (directory / actor).write_text(token)
        credentials.append({"token": token, "actor_id": actor, "scope": SCOPE, **permissions})
    Path(os.environ["XP_CREDENTIALS_FILE"]).write_bytes(encode(credentials))
    (directory / "publisher.header").write_text(f"Authorization: Bearer {(directory / 'publisher').read_text()}\n")


def example(name):
    return json.loads((ROOT / "contracts/v1/examples" / f"{name}.json").read_bytes())


def artifact(directory, filename, content):
    (directory / filename).write_bytes(content)
    digest = sha256(content).hexdigest()
    target = Path(os.environ["XP_ARTIFACT_ROOT"]).joinpath(*SCOPE.values())
    target.mkdir(parents=True, exist_ok=True)
    (target / digest).write_bytes(content)
    return {"digest": f"sha256:{digest}", "media_type": "application/json"}


def publish(directory, api):
    admin = (directory / "publisher").read_text()
    iteration = example("iteration")
    subjects = {}
    for number in range(100):
        subject = {"unit": "user", "subject_id": f"latency-fixture-{number}"}
        bucket = hash_details(SCOPE, iteration, subject)["variant_bucket"]
        arm = variant_for_bucket(iteration["variants"], bucket)["variant_id"]
        subjects.setdefault(arm, subject)
        if len(subjects) == 2:
            break
    assert len(subjects) == 2
    eligibility = {"schema_version": VERSION, "subjects": list(subjects.values())}
    iteration["eligibility"] = artifact(directory, "eligibility.json", encode(eligibility))
    request(api + "/experiments", admin, example("experiment"))
    request(api + "/metrics", admin, example("metric"))
    for arm, manifest_file in [("A", "pipeline"), ("B", "pipeline-candidate")]:
        manifest = example(manifest_file)
        manifest["components"][0]["artifact"] = artifact(directory, "runtime.json", b"{}")
        if arm == "A":
            policy = {"schema_version": VERSION, "scope": SCOPE, "policy_id": f"latency-{arm}",
                      "experiment_id": EXPERIMENT, "experiment_version": 1, "variant_id": arm, "currency": "USD",
                      "max_cost_per_execution": 40, "max_tokens_per_execution": 40, "max_agent_turns": 1,
                      "max_tool_calls": 0, "max_variant_spend_per_hour": 80}
            manifest["components"].append({"component_id": "breaker", "role": "guardrail",
                                           "artifact": artifact(directory, f"policy-{arm}.json", encode(policy))})
        request(api + "/pipelines", admin, manifest)
    request(api + "/iterations", admin, iteration)
    request(api + f"/experiments/{EXPERIMENT}/state", admin,
            {"schema_version": VERSION, "state": "running", "traffic_basis_points": 10000,
             "experiment_version": 1}, method="PUT")
    snapshot, _ = request(api + "/snapshot", admin)
    (directory / "snapshot.json").write_bytes(snapshot)
    return iteration, subjects


class TraceBackend(BaseHTTPRequestHandler):
    def __init__(self, directory, *args):
        self.directory = directory
        super().__init__(*args)

    def do_GET(self):
        if self.headers.get("Authorization") or self.headers.get("Referer"):
            self.send_error(403)
            return
        url = urlsplit(self.path)
        for path in self.directory.glob("*/span.json"):
            body = path.read_bytes()
            span = json.loads(body)
            if (url.path == "/jaeger/trace/" + span["trace_id"]
                    and parse_qs(url.query).get("uiFind") == [span["span_id"]]):
                self.send_response(200)
                self.send_header("Content-Type", "application/json")
                self.end_headers()
                self.wfile.write(body)
                return
        self.send_error(404)


def traces(directory):
    with ThreadingHTTPServer(("127.0.0.1", 0), partial(TraceBackend, directory)) as backend:
        ready = directory / "trace-ui.ready"
        ready.write_text(f"http://127.0.0.1:{backend.server_port}/jaeger")
        ready.replace(directory / "trace-ui-url")
        backend.serve_forever()


class Runtime(BaseHTTPRequestHandler):
    def __init__(self, token, serving, pipeline, manifest, arm, outcome, duration, measured_cost, observed,
                 span_file, *args):
        self.token, self.serving, self.pipeline, self.manifest = token, serving, pipeline, manifest
        self.arm, self.outcome, self.observed = arm, outcome, observed
        self.duration, self.measured_cost = duration, measured_cost
        self.span_file = span_file
        super().__init__(*args)

    def do_POST(self):
        if self.path != "/v1/pipeline-turns" or self.headers.get("Authorization") != f"Bearer {self.token}":
            self.send_error(403)
            return
        envelope = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
        turn = envelope["turn"] if self.arm == "A" else envelope
        expected = {"schema_version": VERSION, "scope": SCOPE, "pipeline": self.pipeline,
                    "manifest_digest": self.manifest, "execution_purpose": "production"}
        if (envelope["schema_version"] != VERSION or any(turn[key] != value for key, value in expected.items())
                or turn["side_effect_policy"] != "runtime_authorized" or turn["max_cost_micros"] != 40):
            self.send_error(403)
            return
        execution = turn["execution_id"]
        if self.arm == "A":
            request(self.serving + "/v1/breakers/reservations", self.token,
                    {"schema_version": VERSION, "execution_id": execution, "step_id": "model",
                     "usage": {"cost": 30, "tokens": 10, "agent_turns": 1, "tool_calls": 0}})
        self.observed.append(execution)
        _, trace_id, parent_id, flags = self.headers["traceparent"].split("-")
        span_id = secrets.token_hex(8)
        assert span_id != parent_id
        span = {"name": "pipeline.turn", "trace_id": trace_id, "span_id": span_id,
                "execution.id": execution, "execution.purpose": turn["execution_purpose"]}
        self.span_file.write_bytes(encode(span))
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.send_header("Traceparent", f"00-{trace_id}-{span_id}-{flags}")
        self.end_headers()
        receipt = {**expected, "execution_id": execution, "outcome": self.outcome,
                   "cost": {"currency": "USD", "micros": self.measured_cost}, "duration_ms": self.duration}
        if self.outcome == "completed":
            receipt["reply"] = self.arm
        self.wfile.write(encode(receipt))


def serve(directory, origin, api, variant, subject, outcome, duration, measured_cost):
    arm, pipeline = variant["variant_id"], variant["pipeline"]
    reader = (directory / "reader").read_text()
    manifest, _ = request(f"{api}/pipelines/{pipeline['pipeline_id']}/{pipeline['pipeline_version']}", reader)
    lane = directory / arm
    lane.mkdir()
    with socket.socket() as listener:
        listener.bind(("127.0.0.1", 0))
        port = listener.getsockname()[1]
    serving = f"http://127.0.0.1:{port}"
    observed = []
    tokens = {role: secrets.token_hex(32) for role in ["serve", "inspect", "runtime"]}
    for role, token in tokens.items():
        (lane / role).write_text(token)
    (lane / "subject.json").write_bytes(encode(subject))
    handler = partial(Runtime, tokens["runtime"], serving, pipeline,
                      "sha256:" + sha256(manifest).hexdigest(), arm, outcome, duration, measured_cost, observed,
                      lane / "span.json")
    with ThreadingHTTPServer(("127.0.0.1", 0), handler) as runtime:
        thread = threading.Thread(target=runtime.serve_forever)
        thread.start()
        try:
            config = {"scope": SCOPE, "listen": f"127.0.0.1:{port}", "allow_loopback_http": True,
                      "serve_token_file": str(lane / "serve"), "inspect_token_file": str(lane / "inspect"),
                      "serving_latency_token_file": str(directory / "latency-writer"),
                      "serving_latency_schema_version": "1.3.0",
                      "registry": {"url": origin, "token_file": str(directory / "reader")},
                      "control": {"url": f"http://127.0.0.1:{runtime.server_port}", "pipeline": pipeline,
                                  "token_file": str(lane / "runtime"), "max_cost_micros": 40}}
            assignment = {"snapshot_file": str(directory / "snapshot.json"),
                          "eligibility_file": str(directory / "eligibility.json"),
                          "subject_file": str(lane / "subject.json"),
                          "assignment_path": str(lane / "assignment.db")}
            if arm == "A":
                config["breaker"] = {**assignment, "policy_file": str(directory / f"policy-{arm}.json"),
                                     "store_path": str(lane / "breaker.db"),
                                     "runtime_actor_id": "runtime", "operator_actor_id": "operator"}
            else:
                config["assignment"] = {**assignment, "experiment_id": EXPERIMENT,
                                        "experiment_version": 1, "variant_id": arm}
            config_file = lane / "config.json"
            config_file.write_bytes(encode(config))
            env = dict(os.environ, XP_SHADOW_CONFIG=str(config_file))
            binary = str(directory / "xp-shadow")
            if arm == "A":
                subprocess.run([binary, "provision-breaker"], env=env, check=True, timeout=10)
            server = subprocess.Popen([binary], env=env)
            try:
                for _ in range(100):
                    if server.poll() is not None:
                        raise RuntimeError(f"serving lane {arm} exited")
                    try:
                        with socket.create_connection(("127.0.0.1", port), timeout=1):
                            pass
                        break
                    except OSError:
                        time.sleep(0.05)
                try:
                    body, headers = request(serving + "/v1/turns", tokens["serve"], {"input": "Summarize the sample ticket."})
                    assert outcome == "completed" and json.loads(body)["reply"] == arm
                except HTTPError as error:
                    with error:
                        assert outcome == "failed" and error.code == 502 and error.read() == b"control turn unavailable\n"
                        headers = error.headers
                assert observed == [headers["X-XP-Execution-ID"]]
                latency_url = api + f"/iterations/{EXPERIMENT}/1/serving-latency?schema_version=1.2.0"
                for _ in range(100):
                    body, _ = request(latency_url, reader)
                    if any(row["variant_id"] == arm for row in json.loads(body).get("outcomes", [])):
                        break
                    time.sleep(0.05)
                else:
                    raise RuntimeError(f"serving lane {arm} did not retain an outcome receipt")
            finally:
                if server.poll() is None:
                    server.terminate()
                    try:
                        server.wait(timeout=10)
                    except subprocess.TimeoutExpired:
                        server.kill()
                        server.wait()
        finally:
            runtime.shutdown()
            thread.join()


def run(directory, origin, api):
    iteration, subjects = publish(directory, api)
    measurements = {"A": ("completed", 400, 10), "B": ("failed", 650, 25)}
    for variant in iteration["variants"]:
        arm = variant["variant_id"]
        serve(directory, origin, api, variant, subjects[arm], *measurements[arm])
    admin = (directory / "publisher").read_text()
    request(api + "/iterations", admin, {**iteration, "experiment_version": 2})
    reader = (directory / "reader").read_text()
    body, _ = request(api + f"/iterations/{EXPERIMENT}/1/serving-latency?schema_version=1.2.0", reader)
    print(body.decode())


if __name__ == "__main__":
    action, path, *args = sys.argv[1:]
    {"prepare": prepare, "run": run, "traces": traces}[action](Path(path), *args)
