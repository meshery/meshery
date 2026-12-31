---
title: mesheryctl-system-token-delete
display_title: false
command: system
subcommand: token
categories: [mesheryctl-system]
aliases:
- /reference/references/mesheryctl/system/token/delete/
---

# mesheryctl system token delete

Delete a token from your meshconfig

## Synopsis

Delete the token with provided token name from your meshconfig tokens. The token name must not be empty or contain only whitespace, and it is matched exactly as stored, including surrounding spaces. A token that a context still uses cannot be deleted; set another token on that context first.
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl system token delete &lt;token-name&gt; [flags]

</div>
</div>
</pre> 

## Examples

<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl system token delete my-token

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
      --config string    path to config file (default "~/.meshery/config.yaml")
  -c, --context string   (optional) temporarily change the current context.
  -v, --verbose          verbose output
  -y, --yes              (optional) assume yes for user interactive prompts.

</div>
</pre>

## See Also

Go back to [command reference index]({{< ref "reference/mesheryctl/_index.md" >}}), if you want to add content manually to the CLI documentation, please refer to the [instruction]({{< ref "project/contributing/cli/cli.md#documenting" >}}) for guidance.
