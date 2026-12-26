---
title: mesheryctl-environment-connection-list
display_title: false
command: environment
subcommand: connection
categories: [mesheryctl-environment]
aliases:
- /reference/references/mesheryctl/environment/connection/list/
---

# mesheryctl environment connection list

List the connections of an environment

## Synopsis

List the connections assigned to an environment.

<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl environment connection list [environmentId] [flags]

</div>
</div>
</pre> 

## Examples

List the connections of an environment
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl environment connection list [environmentId]

</div>
</div>
</pre> 

List a specific page of the connections of an environment
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl environment connection list [environmentId] --page 2 --pagesize 5

</div>
</div>
</pre> 

## Options

<pre class='codeblock-pre'>
<div class='codeblock'>
  -h, --help           help for list
  -p, --page int       Page number (default 1)
      --pagesize int   Number of connections per page (default 10)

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
