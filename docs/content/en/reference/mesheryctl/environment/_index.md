---
title: mesheryctl-environment
display_title: false
command: environment
subcommand: nil
categories: [mesheryctl-environment]
aliases:
- /reference/references/mesheryctl/environment/
---

# mesheryctl environment

Manage environments

## Synopsis

Create, update, delete, list or view details of environment(s) of a specific organization

<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl environment [flags]

</div>
</div>
</pre> 

## Examples

Create an environment in an organization
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl environment create --orgId [orgId] --name [name] --description [description]

</div>
</div>
</pre> 

Delete an environment in an organization
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl environment delete environment-id

</div>
</div>
</pre> 

List of registered environments in an organization
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl environment list --orgId [orgId]

</div>
</div>
</pre> 

View a particular environment
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl environment view --orgId [orgId]

</div>
</div>
</pre> 

List, add or remove the connections of an environment
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl environment connection list [environmentId]

</div>
</div>
</pre> 

Rename an environment or change its description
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
  -h, --help   help for environment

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
