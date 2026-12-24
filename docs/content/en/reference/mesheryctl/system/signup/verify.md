---
title: mesheryctl-system-signup-verify
display_title: false
command: system
subcommand: signup
categories: [mesheryctl-system]
aliases:
- /reference/references/mesheryctl/system/signup/verify/
---

# mesheryctl system signup verify

Verify a pending account sign-up with a six-digit code

## Synopsis

Verify a pending sign-up started with 'mesheryctl system signup start' and save the minted API token.

Tokens are written only to the Meshery context and token file that started the sign-up; if another
context is active or its token assignment changed, switch back (or pass --context/-c / use
'mesheryctl system token set') before verifying.
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl system signup verify [flags]

</div>
</div>
</pre> 

## Examples

Verify the only pending sign-up with its six-digit code and print JSON output.
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl system signup verify --code 123456 -o json

</div>
</div>
</pre> 

Verify a specific pending sign-up by ID.
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl system signup verify --signup-id 00000000-0000-0000-0000-000000000000 --code 123456 -o json

</div>
</div>
</pre> 

## Options

<pre class='codeblock-pre'>
<div class='codeblock'>
      --code string            six-digit verification code sent to your email
  -h, --help                   help for verify
  -o, --output-format string   output format (json)
      --signup-id string       sign-up ID returned by 'system signup start' (optional when only one sign-up is pending)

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
