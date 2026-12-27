"""Exercise deploy-design.sh against a local HTTP server and kubectl stand-in."""

import http.server
import json
import os
from pathlib import Path
import socket
import subprocess
import tempfile
import threading
import unittest


SCRIPT = Path(__file__).with_name("deploy-design.sh").resolve()
DESIGN = Path(__file__).with_name("deploy-design.yaml").resolve()


def free_port():
    with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as sock:
        sock.bind(("127.0.0.1", 0))
        return sock.getsockname()[1]


class DeployDesignScriptTest(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.work = Path(directory.name)
        self.state = {
            "requests": [],
            "registry_calls": 0,
            "deploy_status": 200,
            "deploy_body": {
                "6f1f3f0e-6c43-4d0e-9a57-0d6a1c1b0002": [
                    {
                        "Summary": [
                            {"IsPrerequisite": True, "Success": False},
                            {"IsPrerequisite": False, "Success": True},
                        ]
                    }
                ]
            },
            "undeploy_status": 200,
            "delay_registry": 0,
        }
        state = self.state

        class Handler(http.server.BaseHTTPRequestHandler):
            def log_message(self, format, *args):
                pass

            def do_GET(self):
                if self.path.startswith("/api/registry/models/kubernetes/components/"):
                    kind = self.path.split("/components/")[1].split("?")[0]
                    state["registry_calls"] += 1
                    ready = state["registry_calls"] > state["delay_registry"]
                    body = {"components": [{"component": {"kind": kind}}] if ready else []}
                    self._reply(200, body)
                    return
                self._reply(404, {"error": "not found"})

            def do_POST(self):
                self._handle_pattern("POST", state["deploy_status"], state["deploy_body"])

            def do_DELETE(self):
                self._handle_pattern(
                    "DELETE",
                    state["undeploy_status"],
                    {"ok": state["undeploy_status"] == 200},
                    on_ok=lambda: (self.server.work_dir / "undeployed").write_text("1"),
                )

            def _handle_pattern(self, method, status, body, on_ok=None):
                length = int(self.headers.get("Content-Length", "0"))
                raw = self.rfile.read(length)
                state["requests"].append(
                    {
                        "method": method,
                        "path": self.path,
                        "cookie": self.headers.get("Cookie"),
                        "body": json.loads(raw.decode("utf-8")),
                    }
                )
                if status == 200 and on_ok is not None:
                    on_ok()
                self._reply(status, body)

            def _reply(self, status, body):
                data = json.dumps(body).encode("utf-8")
                self.send_response(status)
                self.send_header("Content-Type", "application/json")
                self.send_header("Content-Length", str(len(data)))
                self.end_headers()
                self.wfile.write(data)

        self.server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Handler)
        self.server.work_dir = self.work
        self.port = self.server.server_address[1]
        self.thread = threading.Thread(target=self.server.serve_forever, daemon=True)
        self.thread.start()
        self.addCleanup(self.server.server_close)
        self.addCleanup(self.server.shutdown)

        self.pid_file = self.work / "pf.pid"
        self.kubectl_log = self.work / "kubectl.log"
        self.object_tries_file = self.work / "object.tries"
        kubectl = self.work / "kubectl"
        kubectl.write_text(
            f"""#!/bin/sh
set -eu
echo "$*" >> "{self.kubectl_log}"
if [ "$1" = "--namespace" ] && [ "$3" = "port-forward" ]; then
    if [ "${{FAKE_PF_EXIT:-0}}" = "1" ]; then
        if [ -n "${{FAKE_PF_EXIT_DELAY:-}}" ]; then
            sleep "$FAKE_PF_EXIT_DELAY"
        fi
        exit 1
    fi
    echo $$ > "{self.pid_file}"
    printf 'Forwarding from 127.0.0.1:%s -> 9081\n' "${{5%%:*}}"
    trap 'exit 0' TERM INT
    while :; do sleep 0.2; done
fi
if [ "$1" = "get" ] && [ "$2" = "namespace" ]; then
    if [ -n "${{FAKE_NS_LOOKUP_ERROR:-}}" ]; then
        printf '%s\n' "$FAKE_NS_LOOKUP_ERROR" >&2
        exit 1
    fi
    if [ "${{FAKE_NS_EXISTS:-0}}" = "1" ]; then
        printf 'NAME STATUS AGE\\ndesign-deploy-test Active 0s\\n'
        exit 0
    fi
    echo 'Error from server (NotFound): namespaces "design-deploy-test" not found' >&2
    exit 1
fi
if [ "$1" = "get" ] && [ "$2" = "namespace/design-deploy-test" ]; then
    if [ -f "{self.work}/undeployed" ] && [ "${{FAKE_ALREADY_DELETED:-0}}" = "1" ]; then
        echo 'Error from server (NotFound): namespaces "design-deploy-test" not found' >&2
        exit 1
    fi
    printf 'NAME STATUS AGE\\ndesign-deploy-test Active 0s\\n'
    exit 0
fi
if [ "$1" = "--namespace" ] && [ "$3" = "get" ]; then
    case "$4" in
        configmap/settings)
            if [ -f "{self.work}/undeployed" ] && [ -n "${{FAKE_GET_ERROR:-}}" ]; then
                printf '%s\n' "$FAKE_GET_ERROR" >&2
                exit 1
            fi
            if [ -f "{self.work}/undeployed" ] && [ "${{FAKE_ALREADY_DELETED:-0}}" = "1" ]; then
                echo 'Error from server (NotFound): configmaps "settings" not found' >&2
                exit 1
            fi
            if [ "${{FAKE_DELAY_OBJECTS:-0}}" = "1" ] && [ ! -f "{self.object_tries_file}" ]; then
                echo 1 > "{self.object_tries_file}"
                echo 'Error from server (NotFound): configmaps "settings" not found' >&2
                exit 1
            fi
            printf 'NAME DATA AGE\\nsettings 1 0s\\n'
            exit 0
            ;;
        deployment/web)
            if [ -f "{self.work}/undeployed" ] && [ "${{FAKE_ALREADY_DELETED:-0}}" = "1" ]; then
                echo 'Error from server (NotFound): deployments.apps "web" not found' >&2
                exit 1
            fi
            printf 'NAME READY UP-TO-DATE AVAILABLE AGE\\nweb 0/2 2 0 0s\\n'
            exit 0
            ;;
        configmap)
            if [ "${{5:-}}" = "settings" ] && [ "${{6:-}}" = "-o" ]; then
                printf '%s' "${{FAKE_GREETING-hello}}"
                exit 0
            fi
            printf 'NAME DATA AGE\\nsettings 1 0s\\n'
            exit 0
            ;;
        deployment)
            if [ "${{5:-}}" = "web" ] && [ "${{6:-}}" = "-o" ]; then
                case "$7" in
                    "jsonpath={{.spec.template.spec.containers[0].image}}")
                        printf '%s' "${{FAKE_IMAGE-nginx:1.14.2}}"
                        ;;
                    "jsonpath={{.spec.replicas}}")
                        printf '%s' "${{FAKE_REPLICAS-2}}"
                        ;;
                    *) exit 2 ;;
                esac
                exit 0
            fi
            printf 'NAME READY UP-TO-DATE AVAILABLE AGE\\nweb 0/2 2 0 0s\\n'
            exit 0
            ;;
        configmap,deployment)
            echo "DIAG: configmap/settings deployment/web"
            exit 0
            ;;
    esac
fi
if [ "$1" = "delete" ] && [ "$2" = "namespace" ]; then
    exit 0
fi
if [ "$1" = "--namespace" ] && [ "$3" = "wait" ]; then
    if [ -n "${{FAKE_WAIT_ERROR:-}}" ]; then
        printf '%s\n' "$FAKE_WAIT_ERROR" >&2
        exit 1
    fi
    echo "$5 condition met"
    exit 0
fi
if [ "$1" = "wait" ]; then
    echo "$3 condition met"
    exit 0
fi
echo "unexpected kubectl args: $*" >&2
exit 2
"""
        )
        kubectl.chmod(0o755)
        self.env = dict(
            os.environ,
            PATH=f"{self.work}:{os.environ['PATH']}",
            PORT=str(self.port),
            PORT_FORWARD_TRIES="60",
            PORT_FORWARD_INTERVAL="0.05",
            REGISTRY_TRIES="3",
            REGISTRY_INTERVAL="0.05",
            OBJECT_TRIES="3",
            OBJECT_INTERVAL="0.05",
        )

    def run_script(self, **overrides):
        return subprocess.run(
            [str(SCRIPT)],
            env={**self.env, **overrides},
            capture_output=True,
            text=True,
            timeout=15,
        )

    def test_deploy_verify_undeploy_happy_path(self):
        self.state["delay_registry"] = 1
        result = self.run_script()
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertIn("ok: the design was deployed, matched and removed", result.stdout)
        self.assertNotIn("Failed to connect", result.stderr)

        expected_design = DESIGN.read_text()
        self.assertEqual(len(self.state["requests"]), 2)
        post, delete = self.state["requests"]
        self.assertEqual(post["method"], "POST")
        self.assertEqual(post["path"], "/api/pattern/deploy?contexts=all")
        self.assertEqual(post["cookie"], "meshery-provider=Local;")
        self.assertEqual(post["body"], {"patternFile": expected_design})
        self.assertEqual(delete["method"], "DELETE")
        self.assertEqual(delete["path"], "/api/pattern/deploy?contexts=all")
        self.assertEqual(delete["body"], {"patternFile": expected_design})

        pf_pid = int(self.pid_file.read_text().strip())
        with self.assertRaises(ProcessLookupError):
            os.kill(pf_pid, 0)

    def test_fails_when_configmap_data_differs(self):
        result = self.run_script(FAKE_GREETING="")
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("the ConfigMap's data is '' in the cluster, the design says 'hello'", result.stderr)
        self.assertIn("DIAG: configmap/settings deployment/web", result.stderr)
        self.assertNotIn("DIAG: configmap/settings deployment/web", result.stdout)
        self.assertIn(
            "delete namespace design-deploy-test --ignore-not-found --wait=false",
            self.kubectl_log.read_text(),
        )

    def test_fails_when_deploy_reports_failed_component_outcome(self):
        self.state["deploy_body"] = {
            "6f1f3f0e-6c43-4d0e-9a57-0d6a1c1b0002": [
                {"Summary": [{"IsPrerequisite": False, "Success": False}]}
            ]
        }
        result = self.run_script()
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("deploy reported failed component outcomes", result.stderr)
        self.assertIn(
            "delete namespace design-deploy-test --ignore-not-found --wait=false",
            self.kubectl_log.read_text(),
        )

    def test_fails_when_deployment_image_differs(self):
        result = self.run_script(FAKE_IMAGE="nginx:latest")
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("the image is 'nginx:latest' in the cluster, the design says 'nginx:1.14.2'", result.stderr)

    def test_fails_when_replicas_differ(self):
        result = self.run_script(FAKE_REPLICAS="1")
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("the number of replicas is '1' in the cluster, the design says '2'", result.stderr)

    def test_fails_when_deploy_returns_non_200(self):
        self.state["deploy_status"] = 500
        result = self.run_script()
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("deploy answered 500", result.stderr)

    def test_fails_when_deploy_reports_missing_outcomes(self):
        for body in (
            {},
            [],
            None,
            {"6f1f3f0e-6c43-4d0e-9a57-0d6a1c1b0002": [{"Summary": []}]},
            {
                "6f1f3f0e-6c43-4d0e-9a57-0d6a1c1b0002": [
                    {"Summary": [{"IsPrerequisite": True, "Success": False}]}
                ]
            },
            {
                "6f1f3f0e-6c43-4d0e-9a57-0d6a1c1b0002": [
                    {"Summary": [{"IsPrerequisite": False, "Success": "true"}]}
                ]
            },
        ):
            with self.subTest(body=body):
                self.state["deploy_body"] = body
                self.kubectl_log.unlink(missing_ok=True)
                result = self.run_script()
                self.assertNotEqual(result.returncode, 0)
                self.assertIn(
                    "deploy response contained no non-prerequisite component outcomes"
                    if body != {"6f1f3f0e-6c43-4d0e-9a57-0d6a1c1b0002": [{"Summary": [{"IsPrerequisite": False, "Success": "true"}]}]}
                    else "deploy reported failed component outcomes",
                    result.stderr,
                )
                self.assertIn(
                    "delete namespace design-deploy-test --ignore-not-found --wait=false",
                    self.kubectl_log.read_text(),
                )

    def test_fails_when_undeploy_leaves_object(self):
        result = self.run_script(FAKE_WAIT_ERROR="timed out waiting for the condition")
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("configmap/settings is still in the cluster", result.stderr)

    def test_refuses_existing_namespace_without_deploy_or_delete(self):
        result = self.run_script(FAKE_NS_EXISTS="1")
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("namespace design-deploy-test already exists", result.stderr)
        self.assertEqual(self.state["requests"], [])
        self.assertNotIn("delete namespace", self.kubectl_log.read_text())

    def test_fails_on_namespace_lookup_error_without_deploy_or_delete(self):
        result = self.run_script(
            FAKE_NS_LOOKUP_ERROR='Error from server (Forbidden): namespaces "design-deploy-test" is forbidden'
        )
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("failed to check whether namespace design-deploy-test exists", result.stderr)
        self.assertEqual(self.state["requests"], [])
        self.assertNotIn("delete namespace", self.kubectl_log.read_text())

    def test_fails_on_non_api_not_found_errors(self):
        cases = [
            (
                {"FAKE_NS_LOOKUP_ERROR": 'context "kind-missing" not found'},
                "failed to check whether namespace design-deploy-test exists",
                False,
            ),
            (
                {"FAKE_GET_ERROR": "executable file not found in $PATH"},
                "failed to check deletion of configmap/settings",
                True,
            ),
            (
                {"FAKE_WAIT_ERROR": 'context "kind-missing" not found'},
                "configmap/settings is still in the cluster",
                True,
            ),
        ]
        for overrides, expected_stderr, expects_deploy in cases:
            with self.subTest(overrides=overrides):
                self.state["requests"].clear()
                (self.work / "undeployed").unlink(missing_ok=True)
                self.kubectl_log.unlink(missing_ok=True)
                result = self.run_script(**overrides)
                self.assertNotEqual(result.returncode, 0)
                self.assertIn(expected_stderr, result.stderr)
                if not expects_deploy:
                    self.assertEqual(self.state["requests"], [])
                    self.assertNotIn("delete namespace", self.kubectl_log.read_text())

    def test_polls_until_deployed_objects_appear(self):
        result = self.run_script(FAKE_DELAY_OBJECTS="1")
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertIn("ok: the design was deployed, matched and removed", result.stdout)

    def test_treats_already_deleted_objects_as_removed(self):
        result = self.run_script(FAKE_ALREADY_DELETED="1")
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertIn("ok: configmap/settings is already deleted", result.stdout)
        self.assertIn("ok: namespace/design-deploy-test is already deleted", result.stdout)

    def test_treats_wait_not_found_as_removed(self):
        result = self.run_script(
            FAKE_WAIT_ERROR='Error from server (NotFound): configmaps "settings" not found'
        )
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertIn("ok: configmap/settings is already deleted", result.stdout)

    def test_fails_fast_when_port_forward_exits(self):
        result = self.run_script(FAKE_PF_EXIT="1", PORT=str(free_port()))
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("kubectl port-forward exited before becoming ready", result.stderr)

    def test_fails_fast_when_port_forward_exits_with_listener_on_port(self):
        result = self.run_script(FAKE_PF_EXIT="1", FAKE_PF_EXIT_DELAY="0.1")
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("kubectl port-forward exited before becoming ready", result.stderr)
        self.assertEqual(self.state["registry_calls"], 0)
        self.assertEqual(self.state["requests"], [])
        self.assertNotIn("delete namespace", self.kubectl_log.read_text())


if __name__ == "__main__":
    unittest.main()
