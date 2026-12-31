---
title: mesheryctl-system-token-create
display_title: false
command: system
subcommand: token
categories: [mesheryctl-system]
aliases:
- /reference/references/mesheryctl/system/token/create/
---

# mesheryctl system token create

Create a token in your meshconfig

## Synopsis

Create the token with provided token name (optionally token path) to your meshconfig tokens. The token name must not be empty or contain only whitespace, and it is stored exactly as typed, so surrounding spaces become part of the name. The -f path must not contain only whitespace; an empty value uses the default auth.json. When -f specifies a relative path to an existing file in the current working directory, it is stored as an absolute path; a bare filename with no matching file in the current directory still resolves under ~/.meshery (so a same-named file in the current working directory takes precedence over ~/.meshery).
	
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl system token create &lt;token-name&gt; [flags]

</div>
</div>
</pre> 

## Examples

<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl system token create my-token -f [token-path]

</div>
</div>
</pre> 

Create a token using the default path, auth.json
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl system token create my-token

</div>
</div>
</pre> 

<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl system token create my-token -f [token-path] --set

</div>
</div>
</pre> 

## Options

<pre class='codeblock-pre'>
<div class='codeblock'>
  -f, --filepath string   Path to the token file. A relative path is looked up in the current directory first, then in ~/.meshery (default auth.json in ~/.meshery)
  -h, --help              help for create
  -s, --set               Set as current token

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
