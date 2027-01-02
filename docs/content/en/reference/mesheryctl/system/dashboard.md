---
title: mesheryctl-system-dashboard
display_title: false
command: system
subcommand: dashboard
categories: [mesheryctl-system]
aliases:
- /reference/references/mesheryctl/system/dashboard/
---

# mesheryctl system dashboard

Open Meshery UI in browser.

## Synopsis

Open Meshery UI in browser.
	
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl system dashboard [flags]

</div>
</div>
</pre> 

## Examples

Open Meshery UI in browser
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl system dashboard

</div>
</div>
</pre> 

Open Meshery UI through port forwarding. If local port 9081 is busy, use an available local port.
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl system dashboard --port-forward

</div>
</div>
</pre> 

Require local port 9081. For either invocation, the last `PORT` entry in the selected Meshery container takes precedence. A literal uses Meshery Server's integer syntax (for example, `9090` is decimal, `0x1000` is hexadecimal, and `010000` is octal) and must resolve to 1–65535. The fallback is the TCP port named `http`, then 8080. If the last `PORT` uses `valueFrom`, the CLI warns and prints the fallback target.
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl system dashboard --port-forward -p 9081

</div>
</div>
</pre> 

(optional) skip opening of MesheryUI in browser.
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl system dashboard --skip-browser

</div>
</div>
</pre> 

<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
Note: Meshery's web-based user interface is embedded in Meshery Server and is available as soon as Meshery starts. The location and port that Meshery UI is exposed varies depending upon your mode of deployment. See accessing \"Meshery UI\" for additional deployment-specific options: https://docs.meshery.io/installation/accessing-meshery-ui.

</div>
</div>
</pre> 

## Options

<pre class='codeblock-pre'>
<div class='codeblock'>
  -h, --help           help for dashboard
  -p, --port int       (optional) Local port for forwarding to the server in the Pod. If the default port is in use and --port is not specified, an available port is chosen. (default 9081)
      --port-forward   (optional) Use port forwarding to access Meshery UI
      --skip-browser   (optional) skip opening of MesheryUI in browser.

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
