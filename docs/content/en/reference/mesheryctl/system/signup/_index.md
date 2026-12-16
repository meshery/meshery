---
title: mesheryctl-system-signup
display_title: false
command: system
subcommand: signup
categories: [mesheryctl-system]
aliases:
- /reference/references/mesheryctl/system/signup/
---

# mesheryctl system signup

Create an account with a remote provider. Ideal for AI agents and MCP server signups.

## Synopsis


Create an account on a remote provider (e.g Meshery Cloud) without a browser.

The command asks the provider for a proof-of-work challenge, solves it, and
registers the account. The provider emails a six-digit verification code to
the address you gave; enter it at the prompt (type 'r' to have the code sent
again). When the address is verified, an API token is saved for the current
context, exactly as 'mesheryctl system login' saves one, so you are signed in.

The password is always read from the terminal at a masked prompt and has to be
confirmed; there is no password flag. Missing --email, --first-name and
--last-name values are asked for interactively. Sign-up needs an interactive
terminal, a running Meshery Server, and a remote provider with the account
sign-up API enabled. The Local provider has no accounts.

For non-interactive scripts or automation, use the split-step subcommands:
'start', 'verify', and 'resend'.
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl system signup [flags]

</div>
</div>
</pre> 

## Examples

Create an account, choosing the remote provider interactively.
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl system signup

</div>
</div>
</pre> 

Create an account on a named provider, supplying the details as flags.
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl system signup -p Meshery --email jane@example.com --first-name Jane --last-name Doe

</div>
</div>
</pre> 

## Options

<pre class='codeblock-pre'>
<div class='codeblock'>
      --email string        email address of the account (asked for when omitted)
      --first-name string   first name (asked for when omitted)
  -h, --help                help for signup
      --last-name string    last name (asked for when omitted)
  -p, --provider string     create the account on the specified provider (run 'mesheryctl system provider list' to see options)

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
