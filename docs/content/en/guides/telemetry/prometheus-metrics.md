---
title: Prometheus Metrics
description: >-
  Explore Prometheus metrics, compose PromQL queries with live preview, and save
  your own panels - all from a registered Prometheus connection.
categories: [performance]
weight: 20
---

The **Telemetry → Metrics** view is a Prometheus-native explorer. Where Grafana
gives you ready-made dashboards to browse, Prometheus has none - so this view
lets you do what Grafana cannot: discover metrics, write
[PromQL](https://prometheus.io/docs/prometheus/latest/querying/basics/),
preview the result live, and save the panels you care about into your own grid.

## Prerequisites

- A registered **Prometheus**
  [Connection]({{< ref "concepts/logical/connections/index.md" >}})
  in the **Connected** or **Registered** state. Add a
  [Credential]({{< ref "concepts/logical/credentials.md" >}})
  if your Prometheus requires authentication. See
  [Telemetry prerequisites]({{< ref "guides/telemetry/_index.md" >}}).

## Open the Metrics view

1. In the Meshery navigation, expand **Telemetry** and select **Metrics**.
2. Use the **connection picker** to choose the Prometheus connection you want
   to query.
3. Check the **connection status** indicator - it pings Prometheus and reports
   reachability and the detected server version.

## Explore metrics and build a query

Once the panels load, select **Add metric**. If loading fails, select **Retry**.

1. **Search metrics** - type to filter the list of available metric names
   served by your Prometheus.
2. **Inspect metadata** - select a metric to see its type (counter, gauge,
   histogram, ...), help text, and unit.
3. **Browse labels** - list a metric's label names and their values to build
   precise matchers.
4. **Write PromQL** - enter an expression and select **Preview** to chart it
   over the current time range.

Both the preview and saved panels expand time macros such as `$__rate_interval`
and `$__interval` using the current time range and query step. When copying a
Grafana query, replace dashboard template variables such as `$job` with the
values you want to query.

In a `label_replace` replacement, `$name` or `${name}` refers to the capture
group named `name` in that call’s regular expression. A capture takes
precedence even when its name matches a time macro. For example,
`label_replace(up, "service", "$name", "job", "(?P<name>[^:]+):.*")` gives
jobs `api:80` and `web:80` distinct `service` labels, so `sum by (service)`
keeps them separate.

With the same regex, a job of `api:80`, and a 15-second query step, the
replacement `$name$__interval` produces `api15s`. Both `${name$__interval}`
and `${name${__interval}}` produce the literal label value `${name15s}`.
Writing the leading dollar as `$$` gives the same label value.

## Save panels

When a query is showing what you want:

1. Give the panel a **title**.
2. Choose a **visualization type** - time series, stat, gauge, or bar.
3. Optionally set a **unit** for axis/value formatting.
4. Select **Add panel**. The explorer closes on success or shows the save error.

Drafts survive list reloads and errors until dismissal or a connection switch.
Wait for a fresh list to add or remove panels. Panels stay with the connection.

## Read the grid

- The grid renders all saved panels, fetching their data in a single batched
  request per refresh.
- The shared **time range** picker and **refresh** controls apply to the whole grid.
- A failing panel shows its error inline without affecting the others.

Each response from Prometheus is limited to 16 MiB. Larger responses return an
explicit error instead of partial JSON. If a query exceeds this limit, shorten
the time range or use more selective label matchers to return fewer series.

## Related

- [Grafana Dashboards]({{< ref "guides/telemetry/grafana-dashboards.md" >}}) -
  for browsing and rendering existing Grafana dashboards.
- [Registering a Connection](
  {{< ref "guides/infrastructure-management/registering-a-connection.md" >}})
