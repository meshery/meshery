---
title: mesheryctl-system-doctor
display_title: false
command: system
subcommand: doctor
categories: [mesheryctl-system]
aliases:
- /reference/references/mesheryctl/system/doctor/
---

# mesheryctl system doctor

Diagnose the health of your Meshery setup

## Synopsis

Doctor prints the active Meshery context (endpoint, platform, provider and
whether its token file exists) and then runs the full set of platform-appropriate
health checks - Docker or Kubernetes, component, version and operator checks - in a
single command, finishing with a consolidated verdict. It exits non-zero if any
check reports an issue. Unsupported platforms are rejected. Use --output-format
json or yaml to get the result in a machine-readable form; there,
tokenConfigured is true only when the token file exists.
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl system doctor [flags]

</div>
</div>
</pre> 

## Examples

Diagnose the current Meshery setup
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl system doctor

</div>
</div>
</pre> 

Get the result as JSON for use in scripts
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl system doctor --output-format json

</div>
</div>
</pre> 

## Options

<pre class='codeblock-pre'>
<div class='codeblock'>
  -h, --help                   help for doctor
  -o, --output-format string   (optional) format to display in [text|json|yaml] (default "text")
  -p, --platform string        Platform to run diagnostics against (docker or kubernetes)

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
