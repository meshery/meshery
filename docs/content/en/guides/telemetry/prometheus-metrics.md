---
title: Prometheus Metrics
description: >-
  Explore Prometheus metrics, preview PromQL queries, and save panels from a
  registered Prometheus connection.
categories: [performance]
weight: 20
---

Use **Telemetry → Metrics** to discover metrics on your Prometheus connection,
preview a [PromQL](https://prometheus.io/docs/prometheus/latest/querying/basics/)
expression, and save it as a panel in your grid.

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
   histogram, ...), help text, and unit. The explorer uses the discovered name
   to look up metadata and fills an empty panel title with that name. It fills
   an empty expression with an exact selector, such as `{__name__="queue-depth"}`.
3. **Preview the query** - use the generated selector or enter your own PromQL
   expression. Select **Preview** to chart it over the current time range.

In both previews and saved panels, dollar signs in a discovered name match
literally in the generated selector. Time macros you enter in a query, such as
`$__rate_interval` and `$__interval`, expand using the current time range and
query step. When copying a
Grafana query, replace dashboard template variables such as `$job` with the
values you want to query. If a quoted string is unfinished, Meshery sends the
opening quote and the rest of the query as typed so Prometheus can report the
syntax error.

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

When using the telemetry `label_values` endpoint, pass the label name as
written, for example `service.tier` or `service-tier`. Meshery handles the
Prometheus encoding. When the reported Prometheus version is older than 3.0.1,
Meshery requests path-safe names literally, as supported by VictoriaMetrics.
Label names containing a slash or equal to `.` or `..` require encoding.
For these names, Meshery returns HTTP 502 with the required version
when the reported Prometheus version is older than 3.0.1.
When a Unicode escape exceeds the Prometheus decoder’s limit, Meshery uses the
literal name if possible. For example, Meshery requests `service🚀` literally
on Prometheus 3.0.1. If the name contains a slash or the decoder would change
the literal name, Meshery returns HTTP 502 for that lookup.
Meshery still attempts the lookup if build information is unavailable, the version is
unknown, or the backend identifies itself as another product. Names such as
`job` go directly to the values lookup.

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
