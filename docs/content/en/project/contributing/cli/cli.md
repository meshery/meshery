---
title: Contributing to Meshery CLI
description: How to contribute to Meshery Command Line Interface.
categories: [contributing]
aliases: [/project/contributing/contributing-cli]
---

`mesheryctl` is written in Golang or the Go Programming Language. For development use [Go version 1.26+](https://go.dev/dl/). `mesheryctl` uses the [Cobra](https://github.com/spf13/cobra) framework. A good first-step towards contributing to `mesheryctl` would be to familiarize yourself with the [Cobra concepts](https://github.com/spf13/cobra#concepts). For manipulating config files, `mesheryctl` uses [Viper](https://github.com/spf13/viper).

{{% alert color="info" title="Meshery CLI Reference Documents" %}}<ul><li><a href="https://docs.google.com/spreadsheets/d/1q63sIGAuCnIeDs8PeM-0BAkNj8BBgPUXhLbe1Y-318o/edit#gid=0">Meshery Command Tracker</a>: Status of mesheryctl command implementation and platform compatibility.</li>
    <li><a href="https://docs.google.com/document/d/1xRlFpElRmybJ3WacgPKXgCSiQ2poJl3iCCV1dAalf0k/edit#">Meshery CLI Commands and Documentation</a>: Detailed documentation of the `mesheryctl` commands.</li>
    <li><a href="https://docs.google.com/spreadsheets/d/13Ir4gfaKoAX9r8qYjAFFl_U9ntke4X5ndREY1T7bnVs/edit?gid=1907616946#gid=1907616946">Meshery Test Plan</a>: Test cases for end-to-end testing of Meshery functionality.</li>
 <li><a href="https://github.com/meshery/meshery/labels/component%2Fmesheryctl">mesheryctl open issues and pull requests</a>: Matching the "component/mesheryctl" label.</li></ul>{{% /alert %}}

{{< member-form >}}

### Designing Commands

The [Meshery CLI Style Guide]({{< ref "project/contributing/cli/ux-guide" >}}) outlines the process by which new commands are designed and contains a collection of principles and conventions that need to be followed while designing `mesheryctl` commands. `mesheryctl` might be the interface that the users first have with Meshery. As such, `mesheryctl` needs to provide a great UX.

### Building CLI

The [`/mesheryctl`](https://github.com/meshery/meshery/tree/master/mesheryctl) folder contains the complete code for `mesheryctl`. Fork and clone the Meshery repo, then run `cd meshery/mesheryctl` from the directory containing your clone. After making changes, run `make` in the `mesheryctl` folder to build the binary. You can then use the binary by, say, `./mesheryctl system start`.

### Read the local configuration

Use `config.GetMesheryCtl` to read the CLI configuration, then call `GetCurrentContext` on the returned `MesheryCtlConfig` to retrieve the active context. After changing a `Context` with its setters, call `config.UpdateContextInConfig` with the context and its name to save it to the active config file (by default, `~/.meshery/config.yaml`). These functions and the `MesheryCtlConfig` type live in `mesheryctl/internal/cli/root/config/config.go`.

### Choose an API response type

For API responses, use the Go models from the version of `github.com/meshery/schemas` pinned in the repository's `go.mod`.

In `mesheryctl/internal/cli/root/connections/list.go`, the table and count paths pass `processConnectionData` to `display.ListAsyncPagination`. The callback's `*connection.ConnectionPage` parameter tells the pagination helper which type to decode.

To find direct imports of `server/models` in the design commands and their tests, run this command from the repository root.

{{< code code=`git grep -nF '"github.com/meshery/meshery/server/models"' -- 'mesheryctl/internal/cli/root/design/*.go'` >}}

Compare the command's API responses in `fixtures/` with the expected output in `testdata/`. Check the following before switching types.

- **Pagination.** The `design/fixtures/list.design.api.response.golden` fixture contains 25 designs and reports `totalCount: 343`. Use the total from the response for the count, even when the current page has fewer rows.
- **Missing fields.** Check empty pages and omitted IDs and timestamps. `TestProcessDesignDataNilFields` in `design/list_test.go` shows the expected output for local and remote providers.
- **Older servers.** `server/models/organization.go` accepts both `totalCount` and `total_count`. Test both spellings before replacing a decoder that supports older responses.

If the generated type lacks a field the command needs, follow the [Meshery Schemas contributor guide]({{< ref "project/contributing/contributing-schemas" >}}) to update the API definition.

### Logging

For logs, `mesheryctl` uses [MeshKit](https://github.com/meshery/meshkit).

### Reporting errors from Meshery Server

Send requests through the `mesheryctl/internal/cli/pkg/api` package or
`utils.MakeRequest`, and return the error they give you. For a failed request it
already carries the message, probable cause, suggested remediation and error
code from the server's JSON error response. The line cobra prints begins, for
example, as follows, with the cause and remediation after it:

```
Error: Unable to list the environments of workspace: workspace not found (meshery-server-1457)
```

A body that is not in that format, such as plain text from a proxy, is shown as
text without control characters. Either is cut to 4 KiB. Do not add the response
body to the error yourself.

A command that wraps the error in its own returns
`utils.WithServerAdvice(err, cause)`, which keeps the server's probable cause and
remediation. To tell failures apart, compare `errors.GetCode(err)` with
`utils.ErrNotFoundCode`, `utils.ErrMesheryServerInternalErrorCode` or
`utils.ErrFailReqStatusCode`, not the text.

### Request transport and credentials

Send authenticated requests through `utils.NewRequest` / `utils.MakeRequest` (or
`mesheryctl/internal/cli/pkg/api`, which wraps them) rather than a raw `http.Client`,
so the shared transport safeguards apply:

- `utils.AddAuthDetails` prints a warning to stderr before attaching auth cookies to a
  non-loopback `http://` request. Loopback HTTP (`localhost`, `127.0.0.0/8`, `::1`)
  stays silent for local development.
- `utils.MakeRequest` prints the same warning when a followed redirect targets a
  non-loopback `http://` URL, so a loopback start cannot silently forward the request
  body in plaintext.
- `utils.MakeRequest` refuses redirects from `https://` to any other scheme with
  `utils.ErrHTTPSDowngradeRedirectCode` instead of following them. `api.makeRequest`
  passes that structured refusal through unchanged; do not rewrite it as a connection
  failure ("Unable to connect to Meshery server"), which would point users at the wrong
  remedy.
- `utils.MakeRequest` refuses method-changing redirects with
  `utils.ErrRedirectChangesMethodCode` (except same-scheme `302` responses, which
  return `utils.ErrInvalidTokenCode` because the `302` check runs before the
  `refused` check).

When changing the request path, add tests covering loopback and non-loopback HTTP,
HTTPS, and redirect downgrades.

### Documenting

The documentation pages for `mesheryctl` reference are made with the help of the Cobra Golang framework and use of GitHub Actions. The [Meshery CLI Reference]({{< ref "reference/mesheryctl/_index.md" >}}) is autogenerated based on docs sections in each of `mesheryctl`'s Golang files. Meshery CLI Reference pages are updated each time a change to its respective `mesheryctl` Golang file is merged into the project's `master` branch. This approach to documentation facilitates a single source of truth for CLI syntax and command behavior, which results in higher quality reference and a reduction in the toil involved in keeping documentation up-to-date. To contribute to the Meshery CLI Reference, follow these steps:

- Go to the required command file in which the documentation has to be created/updated (mainly under /mesheryctl/internal/cli/root/...)
- Then, edit the Cobra macro variables present in the each file. An example is given below for reference.

{{< code code=`var startCmd = &cobra.Command{
Use:   "start",
Short: "Start Meshery",
Long:  'Start Meshery and each of its components.',
Args:  cobra.NoArgs,
Example:
// Start meshery
mesheryctl system start

// To create a new context for in-cluster Kubernetes deployments and set the new context as your current-context
mesheryctl system context create k8s -p kubernetes -s,
Annotations: linkScreenshot,
...` >}}

  The variables present in above sample will be used in creating the doc pages for the specific command

Also, if the screenshot is present in the command, an `Annotation` macro variable (of `map[string]string` type) containing the `link` and the `caption` has to be added at the bottom of the `Examples` field in the command file. The image file has to be included in the `docs/content/en/reference/images` folder in **PNG** format. The screenshot field is given for reference below

{{< code code=`var linkDocPatternApply = map[string]string{
 "link":    "![pattern-apply-usage](../../images/patternApply.png)",
 "caption": "Usage of mesheryctl design apply",
}
...
Example:
// apply a pattern file
mesheryctl design apply -f [file | URL]

// deploy a saved design
mesheryctl design apply [design-name]
Annotations: linkDocPatternApply,
...` >}}

{{% alert color="warning" title="Avoid documentation being overwritten" %}}It is advised not to modify the changes in `docs` folder, rather should be done in `mesheryctl` folder as the changes will get overwritten by the CI workflows.{{% /alert %}}

### Adding New/Removing Existing commands in the reference index

Though the command page is generated automatically by the Cobra CLI library, there are chances where the command does not appear in the [reference index page]({{< ref "reference/mesheryctl/_index.md" >}}). In such cases, the command details must be manually added to the reference index YAML file. This is generally done by editing the below two files:

- [cmds.yml](https://github.com/meshery/meshery/blob/master/docs/data/mesheryctlcommands/cmds.yml) - The YAML file containing the data about the commands
- [_index.md](https://github.com/meshery/meshery/blob/master/docs/content/en/reference/mesheryctl/_index.md) - The markdown page of the command reference documentation

### Preserving Manually Added Documentation

`mesheryctl` uses Cobra CLI library and GitHub Actions to automate the generation of command documentation pages. On occasion, additional documentation beyond that included in the `mesheryctl` Golang files is ideal to capture and include in the CLI reference pages. Contributors are encouraged to add more usage examples, screenshots to any of the CLI reference pages. To protect any manually added content and ensure it remains intact after regeneration, create a separate Hugo `shortcode` file. Follow file naming scheme outlined below:

If your mesheryctl docs end like this, add a shortcode at the end of the file. An example is given below

{{< code code=`Example:
// apply a pattern file
mesheryctl design apply -f [file | URL]

// deploy a saved design
mesheryctl design apply [design-name],
Annotations: linkDocPatternApply,
...
<pre class='codeblock-pre'>
<div class='codeblock'>
      --config string   path to config file (default "/home/runner/.meshery/config.yaml")
  -t, --token string    Path to token file default from current context
  -v, --verbose         verbose output

</div>
</pre>
{{< permalink-of-file >}}` >}}

## Quality

### Linting

`mesheryctl` uses [golangci-lint](https://github.com/golangci/golangci-lint) with the repo-wide configuration at `.github/.golangci.yml`, plus Meshery's repo-specific Go analyzers - notably the one that fails the build when a `gorm` `ORDER BY` clause is built from an unsanitized value. Run both from `mesheryctl/`:

{{< code code=`make lint` >}}

That target is the CLI-scoped equivalent of the two jobs that gate your pull request in [`.github/workflows/go-testing-ci.yml`](https://github.com/meshery/meshery/blob/master/.github/workflows/go-testing-ci.yml): `golangci-lint-cli` applies the same shared configuration to `mesheryctl`, and `golangci-lint-server` runs the `ORDER BY` analyzer over the whole root module, `mesheryctl` included. What each rule protects and what to do when one fires is in [Go Lint Rules]({{< ref "project/contributing/contributing-lint.md" >}}).

### Testing

### Key Test Writing Principles

The following key principles should be taken to mind when writing tests:

1. Golang’s standard library will be used to write tests.
2. The tests should cover all possible use cases and not just the happy paths.
3. Integration tests should contain the keyword **“Integration”** in the title and should be marked to be skipped under unit testing. (See below)
4. **Fixtures** are mock/raw data to use(for e.g. API response to mock an HTTP call).
5. **Testdata** is the expected response of mesheryctl commands or functions.
6. The mock data and the expected responses are stored in the **golden files**.
7. Table formatted tests are performed on functions and commands.
8. The version in utils.NewTestHelper() should be updated regularly.
9. Golden files should be updated synchronously as API responses, mesheryctl outputs are updated.

**References**

- [jarcoal/httpmock](https://github.com/jarcoal/httpmock)
- [Unit testing CLIs in Go](https://medium.com/swlh/unit-testing-cli-programs-in-go-6275c85af2e7)
- [How to test CLI commands with Go and Cobra](https://gianarb.it/blog/golang-mockmania-cli-command-with-cobra)
- [Contributing to Meshery API Swagger Documentation](https://www.youtube.com/watch?v=NAvt6B5kNIQ)

#### Unit Tests

Unit tests and integration tests are essential to make each mesheryctl release robust and of high quality. Below you will find guidelines to write unit tests and integration tests and examples of how they are implemented in mesheryctl.

Unit test code coverage reports can be found in the [CodeCov logs](https://app.codecov.io/gh/meshery/meshery/). _Note: GitHub login may be required for access._

### Integration Tests

**Marking integration tests under unit tests**

Since there is no straightforward way to mark unit tests and integration tests differently. Here we use the `--short` flag while running tests to differentiate between unit tests and integration tests.

{{< code code=`func TestPreflightCmdIntegration(t *testing.T) {
   // skipping this integration test with --short flag
   if testing.Short() {
       t.Skip("skipping integration test")
   }
}` >}}

In the above code sample, the test is marked with **“Integration”** in the title and if a `--short` flag is passed with the command, this test is skipped.

### Running tests in GitHub workflows

#### Unit tests

{{< code code=`go test --short ./... -race -coverprofile=coverage.txt -covermode=atomic` >}}

#### Integration tests

{{< code code=`go test -run Integration ./... -race -coverprofile=coverage.txt -covermode=atomic` >}}

#### Updating golden files

Test packages that compare against golden files declare an `update` flag:

{{< code code=`var update = flag.Bool("update", false, "update golden files")` >}}

Pass it after `-args` so `go test` hands it to the test binary rather than
interpreting it itself. Regenerate only the package you are changing:

{{< code code=`cd mesheryctl && go test --short ./internal/cli/root/relationships/ -args -update` >}}

{{% alert color="warning" title="A golden file must encode intended behavior" %}}
`-update` rewrites the expectation to whatever the command currently prints, so
it will just as happily record a regression. After regenerating, read the diff
and confirm each change is output you actually want users to see - correct
message text, a documentation URL that resolves, the right set of subcommands.
If the diff shows the command is wrong, fix the command and regenerate; never
let `-update` settle a disagreement between the test and the code.
{{% /alert %}}

**Fixtures** and **testdata** are not interchangeable (see "Key Test Writing
Principles" above): `-update` regenerates only the expected output under
`testdata/`. When a wire contract changes, the fixture holding the mocked
response is usually the file that has gone stale - updating only the expectation
bakes the broken behavior into the test.

#### The shared meshconfig fixture is read-only

`utils.SetupContextEnv` loads `mesheryctl/pkg/utils/TestConfig.yaml`, and almost
every command package reaches it through `utils.InitTestEnvironment`. Because
`go test ./mesheryctl/...` runs each package as its own process and several of
them at once, that one file is mutable state shared across concurrent
processes.

Any command that persists configuration - including `system channel set`,
`system context create/delete/switch`, `system provider set/reset`, and
`system token create/delete/set` - calls `viper.WriteConfig`, which truncates the
active config file before rewriting it. Point viper at the shared fixture and a
sibling package reading it inside that window parses an empty document and gets
no error for it, leaving an empty `current-context`. The next request made with
that config reaches `MesheryCtlConfig.GetBaseMesheryURL`, which calls
`Log.Fatal` and exits the whole test binary, so the run reports a bare
package-level `FAIL` that names no test and points at no assertion.

`SetupContextEnv` therefore hands each test a private copy of the fixture
through `utils.CopyMeshconfigFixture`. A test that needs a writable meshconfig
must use that helper, or `utils.SetupCustomContextEnv` with a testdata file of
its own. Never point viper at `pkg/utils/TestConfig.yaml` directly.

{{% alert color="warning" title="A fixture write can look harmless" %}}
`system channel set stable` rewrote the shared fixture with byte-identical
content, so it left the working tree clean and nothing in review suggested a
test was writing to it. The truncate is what breaks sibling packages, not the
content, and only the file's modification time recorded that it happened.
{{% /alert %}}

#### End-to-end Tests

End-to-end testing of mesheryctl uses the Bash Automated Testing System (BATS) framework to define and execute CLI tests. See [Contributing to Meshery CLI End-to-End Tests]({{< ref "project/contributing/cli/tests/index.md" >}})
