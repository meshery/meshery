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

Run pre-deploy security checks on a design

## Synopsis

Run pre-deploy security analysis on a local Meshery design file without connecting to a Kubernetes cluster.

Runs the pre-deploy security rules in server/policies/security (currently SEC-RBAC-001, SEC-NET-001, SEC-SECRET-001, and SEC-POD-001).
By default, runs offline and analyzes the design file as provided; does not run relationship evaluation or mutators, so unevaluated designs can report clean.

Pass --evaluate to evaluate relationships via Meshery Server in memory before analysis without modifying the local design file; findings from both the original and evaluated designs are merged and deduplicated so evaluation cleanup cannot drop an offline finding.

Exits 0 when no findings are reported, 2 when one or more findings are detected, and 1 when the command fails.


<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl design analyze [flags]

</div>
</div>
</pre> 

## Examples

Analyze a design file offline (table output)
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl design analyze -f ./my-design.yaml

</div>
</div>
</pre> 

Evaluate relationships via Meshery Server in memory, then analyze
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl design analyze -f ./my-design.yaml --evaluate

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
      --evaluate               Evaluate relationships via Meshery Server in memory before analysis (does not modify the file)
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
