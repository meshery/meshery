---
title: mesheryctl-design-undeploy
display_title: false
command: design
subcommand: undeploy
categories: [mesheryctl-design]
aliases:
- /reference/references/mesheryctl/design/undeploy/
---

# mesheryctl design undeploy

Undeploy design

## Synopsis

Undeploy design will trigger undeploy by full ID, exact design name, or a unique ID prefix, or from a file or URL. Full IDs are matched case-insensitively and take precedence over names; exact names take precedence over ID prefixes. Name prefixes are not accepted, and duplicate exact names are rejected.
	
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl design undeploy [design-id | design-name] [flags]

</div>
</div>
</pre> 

## Examples

Undeploy design by its ID, exact name, or unique ID prefix
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl design undeploy [design-id | design-name]

</div>
</div>
</pre> 

Undeploy design by providing file path or URL
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl design undeploy -f [file | URL]

</div>
</div>
</pre> 

Undeploy a design and wait up to 2 minutes per resource for resources to be deleted
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl design undeploy -f [file | URL] --wait --wait-timeout 2m

</div>
</div>
</pre> 

Preview undeploying a design using a server-side dry run
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl design undeploy -f [file | URL] --dry-run

</div>
</div>
</pre> 

## Options

<pre class='codeblock-pre'>
<div class='codeblock'>
      --dry-run               Perform a server-side dry run without applying changes
  -f, --file string           Path to design file or URL
  -h, --help                  help for undeploy
      --wait                  Wait for design resources to reach the desired state
      --wait-timeout string   Maximum time to wait per resource when --wait is set (Go duration, e.g. 90s, 2m; max 30m)

</div>
</pre>

## Options inherited from parent commands

<pre class='codeblock-pre'>
<div class='codeblock'>
      --config string   path to config file (default "~/.meshery/config.yaml")
  -t, --token string    Path to token file default from current context
  -v, --verbose         verbose output

</div>
</pre>

## See Also

Go back to [command reference index]({{< ref "reference/mesheryctl/_index.md" >}}), if you want to add content manually to the CLI documentation, please refer to the [instruction]({{< ref "project/contributing/cli/cli.md#documenting" >}}) for guidance.
