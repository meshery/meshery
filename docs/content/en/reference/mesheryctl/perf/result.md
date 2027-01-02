---
title: mesheryctl-perf-result
display_title: false
command: perf
subcommand: result
categories: [mesheryctl-perf]
aliases:
- /reference/references/mesheryctl/perf/result/
---

# mesheryctl perf result

List performance test results

## Synopsis

List all the available test results of a performance profile.
	Duration is the runner's measured elapsed time in seconds, rounded to the nearest millisecond. A missing or zero measurement displays as N/A.
	
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl perf result [profile-name] [flags]

</div>
</div>
</pre> 

## Examples

List Test results (maximum 25 results)
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl perf result saturday-profile

</div>
</div>
</pre> 

View other set of performance results with --page (maximum 25 results)
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl perf result saturday-profile --page 2

</div>
</div>
</pre> 

View single performance result with detailed information
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl perf result saturday-profile --view

</div>
</div>
</pre> 

## Options

<pre class='codeblock-pre'>
<div class='codeblock'>
  -h, --help           help for result
  -p, --page int       (optional) List next set of performance results with --page (default = 1) (default 1)
  -s, --pagesize int   (optional) Number of performance results to be displayed per page (default = 25) (default 25)
      --view           (optional) View single performance results with more info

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

## Screenshots

Usage of mesheryctl perf result
![perf-result-usage](../../../images/perf-result.png)

## See Also

Go back to [command reference index]({{< ref "reference/mesheryctl/_index.md" >}}), if you want to add content manually to the CLI documentation, please refer to the [instruction]({{< ref "project/contributing/cli/cli.md#documenting" >}}) for guidance.
