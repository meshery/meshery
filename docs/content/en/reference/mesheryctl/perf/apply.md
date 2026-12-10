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

Run a performance test using an existing profile or create one using flags. Use `--profile-id` to select an existing profile by UUID. This flag cannot be combined with a profile name, and it never creates a profile when the ID is not found. When multiple profiles share a name, select one from an interactive terminal without `--yes`; use `--profile-id` for non-interactive runs.
	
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

Execute a Performance test with a specific performance profile ID
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl perf apply --profile-id 906f8876-33b5-4a97-906e-7a409d3b8ae9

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

## Options

<pre class='codeblock-pre'>
<div class='codeblock'>
  -b, --body string                  (optional) Load test body. Can be a filepath/string
      --cert-path string             (optional) Path to the certificate to be used for the load test
      --concurrent-requests string   (optional) Number of Parallel Requests
      --disable-cert                 (optional) Do not use certificate present in the profile
      --duration string              (optional) Length of test (e.g. 10s, 5m, 2h). For more, see https://golang.org/pkg/time/#ParseDuration
  -f, --file string                  (optional) File containing SMP-compatible test configuration. For more, see https://smp-spec.io
  -h, --help                         help for apply
      --load-generator string        (optional) Load-Generator to be used (fortio)
      --mesh string                  (optional) Name of the infrastructure
      --name string                  (optional) Name of the Test
      --options string               (optional) Additional options to be passed to the load generator. Can be a json string or a filepath containing json
      --profile-id string            (optional) ID (UUID) of an existing performance profile to run
      --qps string                   (optional) Queries per second
      --url string                   (optional) Endpoint URL to test (required with --profile)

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
