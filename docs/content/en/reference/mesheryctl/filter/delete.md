---
title: mesheryctl-filter-delete
display_title: false
command: filter
subcommand: delete
categories: [mesheryctl-filter]
aliases:
- /reference/references/mesheryctl/filter/delete/
---

# mesheryctl filter delete

Delete a filter file

## Synopsis

Delete a filter file using the name or ID of a filter.
	
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl filter delete [filter-name | ID] [flags]

</div>
</div>
</pre> 

## Examples

Delete the specified WASM filter file using name or ID
A unique prefix of the name or ID can also be provided. ID prefixes are checked before names, so provide the full ID to select a filter unambiguously. An exact name match takes precedence over longer names sharing the prefix. If the prefix matches more than one filter, the command fails; provide more characters or the full name or ID.
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl filter delete [filter-name | ID]

</div>
</div>
</pre> 

## Options

<pre class='codeblock-pre'>
<div class='codeblock'>
  -h, --help   help for delete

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
