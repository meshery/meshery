---
title: mesheryctl-system-stop
display_title: false
command: system
subcommand: stop
categories: [mesheryctl-system]
aliases:
- /reference/references/mesheryctl/system/stop/
---

# mesheryctl system stop

Stop Meshery

## Synopsis

Stop all Meshery containers / remove all Meshery resources.

For Kubernetes installations, `--force` deletes only resources owned by the
`meshery` or `meshery-operator` Helm releases in the Meshery namespace. Resources
owned by other Helm releases are preserved. With `--keep-namespace`, the
namespace remains after the cleanup.
	
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl system stop [flags]

</div>
</div>
</pre> 

## Examples

Stop Meshery
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl system stop

</div>
</div>
</pre> 

Reset Meshery's configuration file to default settings.
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl system stop --reset

</div>
</div>
</pre> 

(optional) keep the Meshery namespace during uninstallation
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl system stop --keep-namespace

</div>
</div>
</pre> 

Stop Meshery forcefully (use it when system stop doesn't work)
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl system stop --force

</div>
</div>
</pre> 

## Options

<pre class='codeblock-pre'>
<div class='codeblock'>
      --force            (optional) uninstall Meshery resources forcefully
  -h, --help             help for stop
      --keep-namespace   (optional) keep the Meshery namespace during uninstallation
      --reset            (optional) reset Meshery's configuration file to default settings.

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
