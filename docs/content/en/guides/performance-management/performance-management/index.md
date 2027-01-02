---
title: Performance Management with Meshery
description: Run a load test against a service endpoint from Meshery UI, mesheryctl, or a CI pipeline, save it as a reusable performance profile, and compare results over time.
aliases: 
- /functionality/performance-management
- /tasks/performance-management
categories: [performance]
command: perf
---

Use this guide to measure the latency and throughput of a service with Meshery. You run a load test against an HTTP or HTTPS endpoint, save its settings as a [performance profile]({{< ref "guides/performance-management/managing-performance/index.md#performance-profiles" >}}) so you can repeat it, and compare the results across runs. Run tests from Meshery UI, from `mesheryctl`, or from your CI pipeline.

## Before you begin

- A running Meshery Server that you are signed in to. See [Installation]({{< ref "installation/_index.md" >}}).
- An endpoint that Meshery Server can reach, such as a service in a cluster that Meshery manages.
- For `mesheryctl`, a signed-in context. See [Authenticate with Meshery via CLI]({{< ref "guides/mesheryctl/authenticate-with-meshery-via-cli/index.md" >}}).

## Run a test from Meshery UI

1. Open **Performance → Profiles**.

    <a href="images/performance-management-dashboard.png"><img alt="Performance Management Dashboard" src="images/performance-management-dashboard.png" /></a>

2. Click **Add Performance Profile**. The **Performance Profile Wizard** opens.

    <a href="images/performance-profiles.png"><img alt="Performance Profiles" src="images/performance-profiles.png" /></a>

3. Fill in the test:
    - **Profile Name**: leave it empty and Meshery generates one.
    - **Technology**: the infrastructure the service runs on, if any.
    - **URL to test**: the endpoint to send load to.
    - **Concurrent requests**, **Queries per second**, and **Duration**: the shape of the load. Duration defaults to 30 seconds. **Run Test** and **Save Profile** need a whole number above zero followed by one unit, `h`, `m` or `s` in either case, such as `90s`, `5m` or `2h`. Other values, including `1.5m` and `1h30m`, are refused and the form stays open with the field marked. Leave queries per second empty to send as many as possible.
    - **Advanced Options** (optional): request headers, cookies, body, and content type as JSON, additional load generator options, and a CA certificate for HTTPS endpoints. Request headers and cookies must be a JSON object of string values (for example, `{"host":"bookinfo.meshery.io"}`) or left blank; other values, including `null` or non-string entries, are rejected by the server with HTTP 400 naming the invalid parameter (`headers` or `cookies`). In Meshery UI, that 400 currently appears as a generic disconnection message instead of naming the field.
    - **Load generator**: Meshery UI runs tests with fortio.

    <a href="images/running-tests.png"><img alt="Performance Test Configuration" src="images/running-tests.png" /></a>

4. Click **Save Profile** to keep the settings, then **Run Test**. The test keeps running in the background if you close the wizard.

    <a href="images/running-tests-spinner.png"><img alt="Running a performance test" src="images/running-tests-spinner.png" /></a>

5. When the test finishes, Meshery opens its results. If multiple tests finish while results are open, Meshery shows each completed run in turn after you dismiss the current results. The chart shows the latency histogram and percentiles.

    <a href="images/result-chart.png"><img alt="Performance test results" src="images/result-chart.png" /></a>

To run a saved profile again, click the run icon on the profile in **Performance → Profiles**. Every run is stored under its profile.

### Compare results

See how to [compare results across runs]({{< ref "guides/performance-management/interpreting-performance-test-results/index.md#compare-results" >}}).

<a href="images/comparison-table.png"><img alt="Selecting test results to compare" src="images/comparison-table.png" /></a>

<a href="images/comparison.png"><img alt="Comparing test results" src="images/comparison.png" /></a>

## Run a test from mesheryctl

`mesheryctl perf apply` takes a profile name. If the profile exists, Meshery runs it. If it doesn't, Meshery creates it from your flags, and `--url` is required unless a [test configuration file](#use-a-test-configuration-file) sets the URL:

```bash
mesheryctl perf apply "istio soak test" --url http://localhost:2323/productpage \
  --concurrent-requests 2 --qps 10 --duration 15s --mesh istio
```

For an existing profile, flags override saved settings for the current run only. Supplying `--header` replaces all saved headers, and supplying `--cookie` replaces all saved cookies. Repeat each flag for every entry you want to send. Omit either flag to keep its saved set.

Pass extra fortio options with `--options` as a JSON string or a file, a request body with `--body`, its media type with `--content-type`, and a CA certificate with `--cert-path`.

### Use a test configuration file

You can also describe the test in a file that follows the [Cloud Native Performance](https://smp-spec.io) (SMP) structure. `mesheryctl` reads the first client in `clients` and the `mesh` name:

```yaml
test:
  smpVersion: v0.0.1
  name: Istio Performance Test
  clients:
    - loadGenerator: fortio
      protocol: http
      connections: 2
      rps: 10
      headers:
        Accept: application/json
      cookies:
        locale: en
      contentType: application/json
      endpointUrls:
        - http://localhost:2323/productpage
  duration: 30m
mesh: istio
```

{{% alert color="warning" title="Use camelCase keys" %}}
`mesheryctl` reads this file with the field names of the current Meshery schema: `smpVersion`, `loadGenerator`, `endpointUrls`, and `contentType`. Older examples use snake_case keys such as `load_generator` and `endpoint_urls`. `mesheryctl` silently ignores those keys, so the test runs without the values you set.
{{% /alert %}}

Pass the file with a profile name. Flags override the values in the file. A setting that is missing from both comes from the saved profile, or from the defaults when Meshery creates the profile. `headers` and `cookies` from the file replace the whole saved set, and are checked the same way as `--header`, `--cookie` and `--content-type`. An empty `headers` or `cookies` map keeps the saved set, so a saved set cannot be cleared from the file. An invalid value in the file stops the run, even when a flag overrides it. An explicit `0` for `rps` or `connections` counts as set:

```bash
mesheryctl perf apply istio-perf -f perf-config.yaml
mesheryctl perf apply istio-perf -f perf-config.yaml --url "http://localhost:2323/productpage?u=test" --qps 5
```

### List profiles and results

```bash
mesheryctl perf profile                     # list profiles, 25 per page
mesheryctl perf profile istio --view        # show one profile in detail
mesheryctl perf result istio-perf           # list a profile's results
mesheryctl perf result istio-perf -o json   # print results as JSON
```

## Run a test in your pipeline

Use the Meshery performance GitHub Action to run a profile or a test configuration file on every push or pull request. See [Run a performance test in your pipeline]({{< ref "guides/infrastructure-management/gitops-with-meshery/index.md#run-a-performance-test-in-your-pipeline" >}}).
