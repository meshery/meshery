---
title: mesheryctl-design-analyze
display_title: false
command: design
subcommand: analyze
categories: [mesheryctl-design]
aliases:
- /reference/references/mesheryctl/design/analyze/
---

# mesheryctl design analyze

Run offline security checks on a design

## Synopsis

Run offline pre-deploy security analysis on a local Meshery design file without connecting to Meshery Server or a Kubernetes cluster.

Runs the pre-deploy security rules in server/policies/security (currently SEC-RBAC-001 and SEC-NET-001).
Analyzes the design file as provided; does not run relationship evaluation or mutators, so unevaluated designs can report clean.

Exits 0 when no findings are reported, 2 when one or more findings are detected, and 1 when the command fails.


<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl design analyze [flags]

</div>
</div>
</pre> 

## Examples

Analyze a design file (table output)
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl design analyze -f ./my-design.yaml

</div>
</div>
</pre> 

Analyze a design file and emit JSON output
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl design analyze -f ./my-design.yaml --output-format json

</div>
</div>
</pre> 

Analyze a design file and emit YAML output
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl design analyze -f ./my-design.yaml -o yaml

</div>
</div>
</pre> 

## Options

<pre class='codeblock-pre'>
<div class='codeblock'>
  -f, --file string            Path to a local Meshery design file (YAML or JSON)
  -h, --help                   help for analyze
  -o, --output-format string   Output format [table|json|yaml] (default "table")

</div>
</pre>

## Options inherited from parent commands

<pre class='codeblock-pre'>
<div class='codeblock'>
      --config string   path to config file (default "~/.meshery/config.yaml")
  -t, --token string    Path to token file default from current context
  -v, --verbose         verbose output

</div>
</pre>

## See Also

Go back to [command reference index]({{< ref "reference/mesheryctl/_index.md" >}}), if you want to add content manually to the CLI documentation, please refer to the [instruction]({{< ref "project/contributing/cli/cli.md#documenting" >}}) for guidance.
