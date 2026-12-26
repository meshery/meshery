---
title: mesheryctl-environment-update
display_title: false
command: environment
subcommand: update
categories: [mesheryctl-environment]
aliases:
- /reference/references/mesheryctl/environment/update/
---

# mesheryctl environment update

Update an environment

## Synopsis

Rename an environment or change its description.
Only the fields you pass change: the command reads the environment first and
sends its current name, description, organization and metadata along with your
change, so nothing else is cleared. Clearing a description is not supported.

<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl environment update [environmentId] --orgId [orgId] [flags]

</div>
</div>
</pre> 

## Examples

Rename an environment
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl environment update [environmentId] --orgId [orgId] --name [name]

</div>
</div>
</pre> 

Change the description of an environment
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl environment update [environmentId] --orgId [orgId] --description [description]

</div>
</div>
</pre> 

Change both
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl environment update [environmentId] --orgId [orgId] --name [name] --description [description]

</div>
</div>
</pre> 

## Options

<pre class='codeblock-pre'>
<div class='codeblock'>
  -d, --description string   (optional) new description of the environment
  -h, --help                 help for update
  -n, --name string          (optional) new name of the environment
      --orgId string         Organization ID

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
