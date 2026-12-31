// Run with: node --test server/gotest-to-allure.test.js
const assert = require("node:assert/strict");
const fs = require("node:fs");
const os = require("node:os");
const path = require("node:path");
const { spawnSync } = require("node:child_process");
const test = require("node:test");

const converter = path.join(__dirname, "gotest-to-allure.js");
const good = "github.com/meshery/meshery/server/good";
const bad = "github.com/meshery/meshery/server/bad";
const time = "2026-01-01T00:00:00Z";
const end = "2026-01-01T00:00:02Z";

function event(Action, Package, extra = {}) {
  return { Action, Package, Time: time, ...extra };
}

function convert(t, events, labels = "") {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), "gotest-allure-"));
  t.after(() => fs.rmSync(dir, { recursive: true, force: true }));
  const input = path.join(dir, "input.jsonl");
  const output = path.join(dir, "results");
  fs.writeFileSync(input, events.map(value => JSON.stringify(value)).join("\n"));
  const run = spawnSync(process.execPath, [converter, input], {
    env: { ...process.env, ALLURE_OUTPUT_PATH: output, ALLURE_LABELS: labels },
    encoding: "utf8",
  });
  assert.equal(run.status, 0, run.stderr);
  return fs.readdirSync(output)
    .filter(file => file.endsWith("-result.json"))
    .map(file => JSON.parse(fs.readFileSync(path.join(output, file), "utf8")));
}

test("package-only failure appears alongside a successful named test", t => {
  const results = convert(t, [
    event("start", good),
    event("run", good, { Test: "TestGood" }),
    event("start", bad),
    event("output", bad, { Output: "FAIL: setup failed\n" }),
    event("pass", good, { Test: "TestGood", Time: end, Elapsed: 2 }),
    event("pass", good, { Time: end, Elapsed: 2 }),
    event("fail", bad, { Time: end, Elapsed: 2 }),
  ]);
  assert.equal(results.length, 2);
  assert.equal(results.find(r => r.name === "TestGood").status, "passed");
  const failure = results.find(r => r.fullName === bad + "::(package failure)");
  assert.ok(failure);
  assert.equal(failure.status, "broken");
  assert.match(failure.statusDetails.message, /setup failed/);
  assert.equal(failure.start, Date.parse(time));
  assert.equal(failure.stop, Date.parse(end));
  assert.deepEqual(failure.labels.find(l => l.name === "project"), { name: "project", value: "Meshery" });
});

test("ordinary named failure is not duplicated by the package failure", t => {
  const results = convert(t, [
    event("start", bad),
    event("run", bad, { Test: "TestBad" }),
    event("output", bad, { Test: "TestBad", Output: "assertion failed\n" }),
    event("fail", bad, { Test: "TestBad", Time: end }),
    event("fail", bad, { Time: end }),
  ]);
  assert.equal(results.length, 1);
  assert.equal(results[0].name, "TestBad");
  assert.equal(results[0].status, "failed");
  assert.equal(results[0].statusDetails.message, "assertion failed");
});

test("successful and skipped package summaries do not create synthetic results", t => {
  assert.deepEqual(convert(t, [
    event("start", good), event("pass", good),
    event("start", bad), event("skip", bad),
  ]), []);
});

test("modern build diagnostics are linked by FailedBuild, preserving CLI labels", t => {
  const dep = "example.com/dependency";
  const results = convert(t, [
    { Action: "build-output", ImportPath: dep, Output: "dependency.go:3: undefined: thing\n" },
    { Action: "build-output", ImportPath: "example.com/unrelated", Output: "unrelated\n" },
    { Action: "build-fail", ImportPath: dep },
    event("start", bad),
    event("output", bad, { Output: "FAIL [build failed]\n" }),
    event("fail", bad, { FailedBuild: dep, Time: end }),
  ], "project=mesheryctl,type=unit");
  assert.equal(results.length, 1);
  assert.equal(results[0].status, "broken");
  assert.equal(results[0].statusDetails.message, "dependency.go:3: undefined: thing\nFAIL [build failed]");
  assert.deepEqual(results[0].labels.filter(l => l.name === "project"), [{ name: "project", value: "mesheryctl" }]);
});

test("package failure without diagnostic still has a useful report", t => {
  const results = convert(t, [event("fail", bad, { Time: undefined, Elapsed: 1 })]);
  assert.equal(results.length, 1);
  assert.equal(results[0].status, "broken");
  assert.match(results[0].statusDetails.message, /package failed/i);
  assert.equal(results[0].stop - results[0].start, 1000);
});

test("two packages can fail on the same build without sharing package output", t => {
  const dep = "example.com/shared";
  const results = convert(t, [
    { Action: "build-output", ImportPath: dep, Output: "# example.com/shared\n" },
    { Action: "build-output", ImportPath: dep, Output: "shared.go:5: missing symbol\n" },
    { Action: "build-fail", ImportPath: dep },
    event("start", good), event("start", bad),
    event("output", good, { Output: "first package\n" }),
    event("output", bad, { Output: "second package\n" }),
    event("fail", bad, { FailedBuild: dep }),
    event("fail", good, { FailedBuild: dep }),
  ]);
  assert.equal(results.length, 2);
  const byName = new Map(results.map(r => [r.fullName, r.statusDetails.message]));
  const diagnostic = "# example.com/shared\nshared.go:5: missing symbol\n";
  assert.equal(byName.get(good + "::(package failure)"), diagnostic + "first package");
  assert.equal(byName.get(bad + "::(package failure)"), diagnostic + "second package");
});

test("a passing test does not hide a subsequent failure of the same package", t => {
  const results = convert(t, [
    event("start", bad), event("run", bad, { Test: "TestPass" }),
    event("pass", bad, { Test: "TestPass" }),
    event("output", bad, { Output: "teardown failed\n" }),
    event("fail", bad, { Time: end }),
  ]);
  assert.deepEqual(results.map(r => r.status).sort(), ["broken", "passed"]);
  assert.equal(results.find(r => r.status === "broken").statusDetails.message, "teardown failed");
});

test("a later package failure is not suppressed by an earlier run of that package", t => {
  const results = convert(t, [
    event("start", bad), event("run", bad, { Test: "TestBad" }),
    event("fail", bad, { Test: "TestBad" }), event("fail", bad),
    event("start", bad), event("fail", bad),
  ]);
  assert.equal(results.length, 2);
  assert.deepEqual(results.map(r => r.status).sort(), ["broken", "failed"]);
});
