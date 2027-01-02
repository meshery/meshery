---
title: mesheryctl-workspace-team-remove
display_title: false
command: workspace
subcommand: team
categories: [mesheryctl-workspace]
aliases:
- /reference/references/mesheryctl/workspace/team/remove/
---

# mesheryctl workspace team remove

Remove a team from a workspace

## Synopsis

Remove a team from a workspace. The team itself is not deleted.

<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl workspace team remove [workspaceId] [teamId] [flags]

</div>
</div>
</pre> 

## Examples

Remove a team from a workspace
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl workspace team remove [workspaceId] [teamId]

</div>
</div>
</pre> 

## Options

<pre class='codeblock-pre'>
<div class='codeblock'>
  -h, --help   help for remove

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
