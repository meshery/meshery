---
title: mesheryctl-version
display_title: false
command: version
subcommand: nil
categories: [mesheryctl-version]
aliases:
- /reference/references/mesheryctl/version/
---

# mesheryctl version

Show Meshery CLI and Server versions

## Synopsis

Version of Meshery command line client - mesheryctl.

If the loaded config is invalid, table output prompts to regenerate it.
Accepting backs up and regenerates the active config file: the path passed
with --config, or ~/.meshery/config.yaml by default.
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl version [flags]

</div>
</div>
</pre> 

## Examples

To view the current version and SHA of release binary of mesheryctl client 
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl version

</div>
</div>
</pre> 

Print client and server versions without checking for updates
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl version -o json

</div>
</div>
</pre> 

<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl version --output-format yaml

</div>
</div>
</pre> 

## Options

<pre class='codeblock-pre'>
<div class='codeblock'>
  -h, --help                   help for version
  -o, --output-format string   Output format (table, json, yaml) (default "table")

</div>
</pre>

## Options inherited from parent commands

<pre class='codeblock-pre'>
<div class='codeblock'>
      --config string   path to config file (default "~/.meshery/config.yaml")
  -v, --verbose         verbose output

</div>
</pre>

## Screenshots

Usage of mesheryctl version
![version-usage](../../images/version.png)

## See Also

Go back to [command reference index]({{< ref "reference/mesheryctl/_index.md" >}}), if you want to add content manually to the CLI documentation, please refer to the [instruction]({{< ref "project/contributing/cli/cli.md#documenting" >}}) for guidance.
