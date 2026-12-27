---
title: mesheryctl-dev-check
display_title: false
command: dev
subcommand: check
categories: [mesheryctl-dev]
aliases:
- /reference/references/mesheryctl/dev/check/
---

# mesheryctl dev check

Run the required Go CI checks locally before pushing

## Synopsis

Check reproduces the Go checks that run in CI (go-testing-ci.yml and
error-codes-updater.yaml) - formatting, golangci-lint, the ORDER BY lint, the
MeshKit error code analysis, short unit tests and DCO sign-offs - so you can
catch failures before you push. It is the mesheryctl equivalent of 'make verify':
lint and formatting look only at your changes relative to --base, so a clean
master passes. Use --fix to auto-apply the formatting and lint fixes.
When a check fails, its output is shown; if the command cannot start or returns
no output, the execution error is displayed instead.

<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl dev check [flags]

</div>
</div>
</pre> 

## Examples

Run every check:
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl dev check

</div>
</div>
</pre> 

Run only formatting and lint, and auto-fix what can be fixed:
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl dev check --only fmt,lint --fix

</div>
</div>
</pre> 

Check only the MeshKit error codes after adding or changing an error:
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl dev check --only errors

</div>
</div>
</pre> 

Compare against a differently named upstream remote:
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl dev check --base upstream/master

</div>
</div>
</pre> 

## Options

<pre class='codeblock-pre'>
<div class='codeblock'>
      --base string    upstream ref that formatting, lint and DCO compare against (default "origin/master")
      --fix            auto-apply fixes for checks that support it (gofmt, golangci-lint)
  -h, --help           help for check
      --only strings   run only the named checks (comma-separated): fmt, lint, errors, test, dco
      --race           run unit tests with the race detector (needs CGO and a C toolchain)

</div>
</pre>

## Options inherited from parent commands

<pre class='codeblock-pre'>
<div class='codeblock'>
      --config string   path to config file (default "~/.meshery/config.yaml")
  -v, --verbose         verbose output

</div>
</pre>

## See Also

Go back to [command reference index]({{< ref "reference/mesheryctl/_index.md" >}}), if you want to add content manually to the CLI documentation, please refer to the [instruction]({{< ref "project/contributing/cli/cli.md#documenting" >}}) for guidance.
