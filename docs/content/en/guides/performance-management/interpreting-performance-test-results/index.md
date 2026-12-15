---
title: Interpreting Performance Test Results
description: Read the latency and throughput results of a Meshery performance test, and compare runs in a way that produces useful conclusions.
categories: [performance]
---

When a performance test finishes, Meshery analyzes the results and stores them
under the test's profile in the [Cloud Native Performance](https://smp-spec.io/)
(SMP) format. You can view, download, and compare them.

## Read a result

Open **Performance → Profiles**, open a profile, and select a result. The chart
shows the latency distribution as a histogram, with the percentiles (such as
p50, p90, and p99) and the achieved queries per second.

The **Performance** dashboard calendar uses the clock time in each saved run's
timestamp. For example, a run recorded at `19:12:58.295+05:30` has a calendar
start time of `19:12:58.295`. If the browser's clock repeats an hour, the
calendar uses the occurrence that matches the recorded offset, or the first
occurrence if neither matches. If the browser's clock skips the recorded time,
the calendar moves it forward by the length of the gap. It adds the elapsed
duration in whole milliseconds to this start time to determine the end.

For example, when the clock moves back from 2:00 AM to 1:00 AM, a 31-minute run
starting at the first 1:50 AM ends at the second 1:21 AM. In day and week views,
the bar spans 31 minutes and its label reads `1:50 AM – 1:21 AM`.
If the final hour of the day repeats and the bar would reach or extend past the
bottom of the day column, the calendar aligns its bottom edge with the final
row. The bar can therefore start above its labeled time. Selecting it still
opens the original run.
For an overnight run, each day's bar includes only the time spent on that day.
If a run starts at 11:00 PM and ends at the second midnight two hours later,
each day shows one hour of the run.

For Fortio runs, the **Errors** field in the result metadata and chart title
shows the percentage of all requests that failed. Meshery uses Fortio's measured
failure count when it is valid. If that count is missing or invalid, Meshery
counts HTTP 2xx and 418 responses and gRPC `SERVING` responses as successes.
All other requests count as failures in that calculation. If the request total
is invalid, or the fallback success counts are invalid or exceed that total,
both displays show `N/A`. Missing or non-finite Fortio result fields (such as
start time, latency statistics, percentiles, QPS, duration, or connection count)
also display `N/A`, and if a run has no latency histogram samples, the chart
displays `No latency samples`.

![Performance results in Meshery](images/performance-dashboard.png)

![Latency histogram of a performance test](images/chart.png)

Latency and throughput are the two signals to examine first. A rising p99 with a
steady p50 usually points to contention or queuing that affects only some
requests.

## Compare results

Compare tests that share a similar configuration. Tests with very different
settings, for example one that ran for 5 minutes and another that ran for an
hour, produce comparisons that are hard to draw conclusions from. To compare,
select two or more results and choose **Compare selected**.

Meshery calculates results with the load generator that ran the test, so compare
results from the same load generator.

If some of the selected runs have no latency histogram samples, Meshery renders
the comparison chart for the runs that do and shows a `<label>: No latency samples`
notice above the chart (`A` or `B` for two-run comparisons, or the run label or
`Result <n>` for three or more runs). When none of the selected runs have
latency samples, the chart displays `No latency samples`.
