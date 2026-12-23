---
title: mesheryctl-perf-apply
display_title: false
command: perf
subcommand: apply
categories: [mesheryctl-perf]
aliases:
- /reference/references/mesheryctl/perf/apply/
---

# mesheryctl perf apply

Run a Performance test

## Synopsis

Run Performance test using existing profiles or using flags.
	
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl perf apply [profile-name] [flags]

</div>
</div>
</pre> 

## Examples

Execute a Performance test with the specified performance profile
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl perf apply meshery-profile [flags]

</div>
</div>
</pre> 

Execute a Performance test with creating a new performance profile
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl perf apply meshery-profile-new --url "https://google.com"

</div>
</div>
</pre> 

Execute a Performance test creating a new performance profile and pass certificate to be used
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl perf apply meshery-profile-new --url "https://google.com" --cert-path path/to/cert.pem

</div>
</div>
</pre> 

Execute a performance profile without using the certificate present in the profile
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl perf apply meshery-profile --url "https://google.com" --disable-cert

</div>
</div>
</pre> 

Run Performance test using SMP compatible test configuration
If the profile already exists, the test will be run overriding the values with the ones provided in the configuration file
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl perf apply meshery-profile -f path/to/perf-config.yaml

</div>
</div>
</pre> 

Run performance test using SMP compatible test configuration and override values with flags
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl perf apply meshery-profile -f path/to/perf-config.yaml [flags]

</div>
</div>
</pre> 

Execute a Performance test with specified queries per second
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl perf apply meshery-profile --url https://192.168.1.15/productpage --qps 30

</div>
</div>
</pre> 

Execute a Performance test with specified infrastructure
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl perf apply meshery-profile --url https://192.168.1.15/productpage --mesh istio

</div>
</div>
</pre> 

Execute a Performance test creating a new performance profile and pass options to the load generator used
If any options are already present in the profile or passed through flags, the --options flag will take precedence over the profile and flag options
Options for fortio - https://github.com/fortio/fortio/blob/v1.57.0/fhttp/httprunner.go#L77-L84
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl perf apply meshery-profile-new --url "https://google.com" --options [filepath|json-string]

</div>
</div>
</pre> 

<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl perf apply meshery-profile-new --url "https://google.com" --options path/to/options.json

</div>
</div>
</pre> 

<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl perf apply meshery-profile-new --url "https://google.com" --load-generator fortio --options '{"MethodOverride": "POST"}'

</div>
</div>
</pre> 

Execute a Performance test with request headers, cookies and a content type
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl perf apply meshery-profile-new --url "https://google.com" --header "Authorization: Bearer token" --cookie "session=abc" --content-type "application/json"

</div>
</div>
</pre> 

## Options

<pre class='codeblock-pre'>
<div class='codeblock'>
  -b, --body string                  (optional) Load test body. Can be a filepath/string
      --cert-path string             (optional) Path to the certificate to be used for the load test
      --concurrent-requests string   (optional) Number of Parallel Requests
      --content-type string          (optional) Content type of the load test body
      --cookie stringArray           (optional) Request cookie to send during the test, as "name=value". Can be used more than once
      --disable-cert                 (optional) Do not use certificate present in the profile
      --duration string              (optional) Length of test (e.g. 10s, 5m, 2h). For more, see https://golang.org/pkg/time/#ParseDuration
  -f, --file string                  (optional) File containing SMP-compatible test configuration. For more, see https://smp-spec.io
      --header stringArray           (optional) Request header to send during the test, as "Name: value". Can be used more than once
  -h, --help                         help for apply
      --load-generator string        (optional) Load-Generator to be used (fortio)
      --mesh string                  (optional) Name of the infrastructure
      --name string                  (optional) Name of the Test
      --options string               (optional) Additional options to be passed to the load generator. Can be a json string or a filepath containing json
      --qps string                   (optional) Queries per second
      --url string                   (optional) Endpoint URL to test (required when creating a new profile, unless the --file configuration sets one; file headers, cookies and content type still apply unless the matching flags replace them)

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

Usage of mesheryctl perf apply
![perf-apply-usage](../../../images/perf-apply.png)

## See Also

Go back to [command reference index]({{< ref "reference/mesheryctl/_index.md" >}}), if you want to add content manually to the CLI documentation, please refer to the [instruction]({{< ref "project/contributing/cli/cli.md#documenting" >}}) for guidance.
