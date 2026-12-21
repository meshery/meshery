---
title: mesheryctl-system-signup-start
display_title: false
command: system
subcommand: signup
categories: [mesheryctl-system]
aliases:
- /reference/references/mesheryctl/system/signup/start/
---

# mesheryctl system signup start

Start account sign-up and save pending verification state

## Synopsis

Start creating an account on a remote provider without entering an interactive verification loop.

The command solves the proof-of-work challenge, generates a PKCE pair, submits the sign-up request,
saves the pending sign-up state locally at 0600 (without storing the password) bound to the active
Meshery context, and exits so a subsequent 'mesheryctl system signup verify' or 'resend' call can
finish sign-up. Verification refuses to write a token into any other context.
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl system signup start [flags]

</div>
</div>
</pre> 

## Examples

Start non-interactive sign-up reading the password from a file and printing JSON output.
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl system signup start -p Meshery --email jane@example.com --first-name Jane --last-name Doe --password-file ./pw.txt -o json

</div>
</div>
</pre> 

Start non-interactive sign-up reading the password from stdin.
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
printf '%s\n' "$PASS" | mesheryctl system signup start -p Meshery --email jane@example.com --first-name Jane --last-name Doe --password-stdin -o json

</div>
</div>
</pre> 

## Options

<pre class='codeblock-pre'>
<div class='codeblock'>
      --email string           email address of the account (asked for when omitted)
      --first-name string      first name (asked for when omitted)
  -h, --help                   help for start
      --last-name string       last name (asked for when omitted)
  -o, --output-format string   output format (json)
      --password-file string   path to file containing the account password
      --password-stdin         read the account password from standard input
  -p, --provider string        create the account on the specified provider (run 'mesheryctl system provider list' to see options)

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
