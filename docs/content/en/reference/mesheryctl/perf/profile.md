---
title: mesheryctl-perf-profile
display_title: false
command: perf
subcommand: profile
categories: [mesheryctl-perf]
aliases:
- /reference/references/mesheryctl/perf/profile/
---

# mesheryctl perf profile

List performance profiles

## Synopsis

List all the available performance profiles.
	
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl perf profile [profile-name] [flags]

</div>
</div>
</pre> 

## Examples

List performance profiles (maximum 25 profiles)
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl perf profile

</div>
</div>
</pre> 

List performance profiles with search (maximum 25 profiles)
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl perf profile test 2

</div>
</div>
</pre> 

View single performance profile with detailed information
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl perf profile test --view

</div>
</div>
</pre> 
The view lists all nonblank endpoints and load generators in API order, separated by commas. Fields with no nonblank values remain empty.

## Options

<pre class='codeblock-pre'>
<div class='codeblock'>
  -h, --help           help for profile
  -p, --page int       (optional) List next set of performance results with --page (default = 1) (default 1)
  -s, --pagesize int   (optional) Number of performance profiles to be displayed per page (default = 25) (default 25)
      --view           (optional) View single performance profile with more info

</div>
</pre>

## Options inherited from parent commands

<pre class='codeblock-pre'>
<div class='codeblock'>
      --config string          path to config file (default "~/.meshery/config.yaml")
  -o, --output-format string   (optional) format to display in [json|yaml]
  -t, --token string           (required) Path to meshery auth config
  -v, --verbose                verbose output
  -y, --yes                    (optional) assume yes for user interactive prompts.

</div>
</pre>

## See Also

Go back to [command reference index]({{< ref "reference/mesheryctl/_index.md" >}}), if you want to add content manually to the CLI documentation, please refer to the [instruction]({{< ref "project/contributing/cli/cli.md#documenting" >}}) for guidance.
