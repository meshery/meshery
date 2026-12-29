---
title: mesheryctl-design-diff
display_title: false
command: design
subcommand: diff
categories: [mesheryctl-design]
aliases:
- /reference/references/mesheryctl/design/diff/
---

# mesheryctl design diff

Semantically compare two designs

## Synopsis

Compare two Meshery designs semantically in one of three modes:
  1. Local vs local (offline, no Meshery Server required):
     mesheryctl design diff <left-file> <right-file>
  2. Local vs saved design on Meshery Server (by ID or exact name):
     mesheryctl design diff -f <file> --against <design-id-or-name>
  3. Policy evaluation preview (pre- vs post-evaluation):
     mesheryctl design diff -f <file> --evaluated

<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl design diff [left-file] [right-file] [flags]

</div>
</div>
</pre> 

## Examples

Compare two local design files offline:
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl design diff v1.yaml v2.yaml

</div>
</div>
</pre> 

Ignore UI layout coordinates and generated UUIDs:
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl design diff v1.yaml v2.yaml --ignore-layout --ignore-ids

</div>
</div>
</pre> 

Compare a local file against a saved design by name or ID:
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl design diff -f design.yaml --against my-design

</div>
</div>
</pre> 

Preview what Meshery's policy engine will change during evaluation:
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl design diff -f design.yaml --evaluated

</div>
</div>
</pre> 

Emit JSON and return exit code 1 when differences exist (for CI):
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl design diff v1.yaml v2.yaml --output-format json --exit-code

</div>
</div>
</pre> 

## Options

<pre class='codeblock-pre'>
<div class='codeblock'>
      --against string         Saved design ID or name on Meshery Server to compare against
      --evaluated              Compare the local design against its policy-evaluated result
      --exit-code              Exit with status 1 if differences are found (command errors also exit 1; inspect output or hasChanges in JSON/YAML to distinguish)
  -f, --file string            Path to local design file (used with --against or --evaluated)
  -h, --help                   help for diff
      --ignore-ids             Ignore generated UUIDs on designs, components, relationships, and models
      --ignore-layout          Ignore UI layout fields such as styles.position, x, y, and whiteboardData
      --output-format string   Output format [text|json|yaml] (default "text")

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
