---
title: mesheryctl-design-drift
display_title: false
command: design
subcommand: drift
categories: [mesheryctl-design]
aliases:
- /reference/references/mesheryctl/design/drift/
---

# mesheryctl design drift

Detect drift between a deployed design and its clusters

## Synopsis

Compare a saved design with the live resources MeshSync recorded for it.
Each component is reported as inSync, drifted, missing, or unknown when it could
not be checked. The command exits with a non-zero status unless every component
is inSync.

Only fields the design sets are compared. Entries added to a ConfigMap, a Secret
or a list are also reported, except for lists of a Pod. Secret values are
compared but never printed. Clusters without resources labeled with the design
are skipped.

The report reflects the last state MeshSync recorded. If a cluster is
disconnected or MeshSync is not running, later changes are not detected.


<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl design drift [design-name | ID] [flags]

</div>
</div>
</pre> 

## Examples

Show how the deployed resources of a design differ from it
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl design drift [design-name | ID]

</div>
</div>
</pre> 

Print the report as JSON
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl design drift [design-name | ID] --output-format json

</div>
</div>
</pre> 

## Options

<pre class='codeblock-pre'>
<div class='codeblock'>
  -h, --help                   help for drift
  -o, --output-format string   (optional) format to display in [table|json|yaml] (default "table")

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
