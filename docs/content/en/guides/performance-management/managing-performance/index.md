---
title: Managing Performance
aliases: 
- /tasks/performance/managing-performance
categories: [performance]
description: Organize load tests into performance profiles, choose and configure the load generator, and read infrastructure metrics alongside your results.
---

Measuring and managing performance is key to operating any infrastructure efficiently. Meshery organizes that work around performance profiles. For step-by-step instructions on running a test, see [Performance Management with Meshery]({{< ref "guides/performance-management/performance-management/index.md" >}}).

## Performance Profiles

A performance profile saves a load test's configuration so you can run the same test again and track how performance changes over time. With profiles you can:

1. Save a test configuration and rerun it from Meshery UI or with `mesheryctl perf apply <profile-name>`.
2. Keep every result of a test in one place, under its profile.
3. Rename a profile that started as an ad hoc test so you can reuse it.

After a load test finishes, the Local Provider timestamps each result as it
saves it under the profile. In both the profile list and the profile details,
`totalResults` counts the profile's saved results and `lastRun` shows the most
recent save time in UTC. A profile with no saved results has a count of zero
and no last-run time.

## Load Generators

Meshery runs tests with [fortio](https://github.com/fortio/fortio), a fast, small, embeddable Go load testing library and command-line tool. Meshery's load generator interface is [extensible]({{< ref "reference/extensibility/_index.md" >}}) to support others.

## Configuring a test

Each test or profile sets:

- The endpoint URL to test.
- Duration.
- Concurrent requests.
- Queries per second.
- Request headers, cookies, body, and content type.
- A CA certificate for HTTPS endpoints.
- Additional options passed straight to the load generator, as JSON.

See [Cloud Native Performance](https://smp-spec.io) for the full description of the test types that Meshery supports.

## Comparing results

Meshery runs statistical analysis when each test finishes and presents latency as a histogram with percentile buckets, alongside throughput. Select two or more results of a profile and choose **Compare selected** to compare their latency and throughput. See [Interpreting Performance Test Results]({{< ref "guides/performance-management/interpreting-performance-test-results/index.md" >}}).

## Infrastructure metrics alongside results

To understand what a test costs your cluster, view your Grafana dashboards and Prometheus metrics in Meshery while the test runs. Register Grafana or Prometheus as a [Connection]({{< ref "guides/infrastructure-management/registering-a-connection.md" >}}), then open **Telemetry**. See [Grafana Dashboards]({{< ref "guides/telemetry/grafana-dashboards.md" >}}) and [Prometheus Metrics]({{< ref "guides/telemetry/prometheus-metrics.md" >}}).
