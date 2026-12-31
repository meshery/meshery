"""Exercise the scheduled deploy step locally with Bash and PyYAML."""

import subprocess
import unittest
from pathlib import Path

import yaml


WORKFLOW = Path(__file__).resolve().parents[1] / "workflows" / "mesheryctl-e2e.yaml"


class ScheduledDeployTest(unittest.TestCase):
    def run_deploy(self, status):
        workflow = yaml.safe_load(WORKFLOW.read_text(encoding="utf-8"))
        steps = workflow["jobs"]["scheduled-test"]["steps"]
        step, = (s for s in steps if s.get("name") == "Deploy Service Mesh")
        # Match the runner's explicit Bash shell and the original custom shell.
        flags = {"bash": ["--noprofile", "--norc", "-eo", "pipefail"], "/bin/bash {0}": []}
        stubs = """
            PATH=
            mesheryctl() { echo "$1 $2" >&2; return "$status"; }
            sleep() { echo "wait $1" >&2; }
        """
        result = subprocess.run(
            ["bash", *flags[step["shell"]], "-c", f"status={status}\n" + stubs + step["run"]],
            capture_output=True, text=True, timeout=5,
        )
        return result.returncode, result.stderr.splitlines()

    def test_failed_deploy_stops_before_wait(self):
        self.assertEqual(self.run_deploy(17), (17, ["adapter deploy"]))

    def test_successful_deploy_waits(self):
        self.assertEqual(self.run_deploy(0), (0, ["adapter deploy", "wait 50"]))


if __name__ == "__main__":
    unittest.main()
