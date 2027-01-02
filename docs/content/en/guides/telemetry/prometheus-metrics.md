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
  in the **Connected** state. Add a
  [Credential]({{< ref "concepts/logical/credentials.md" >}})
  if your Prometheus requires authentication. See
  [Telemetry prerequisites]({{< ref "guides/telemetry/_index.md" >}}).
  Use the Prometheus base URL, including any reverse proxy path prefix. Meshery
  rejects URLs with a query string or fragment, including a trailing `?` or `#`,
  before Telemetry contacts Prometheus.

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

Pass the exact name in the `label` query parameter of the telemetry
`label_values` endpoint. Meshery trims surrounding whitespace and returns
HTTP 400 when `label` is missing or blank, before connection lookup. Meshery
looks up unambiguous legacy names such as `job` and `U__6a_ob` directly. When
the spelling depends on the backend’s decoder, Meshery checks its build
information.

- If the backend reports a Prometheus compatibility version older than 3.0.1,
  Meshery looks up names such as `service.tier` and `service-tier` literally.
  VictoriaMetrics v1.122.0 reports version 2.24.0 when its build information
  is accessible. With a reported version older than 3.0.1, Meshery
  returns HTTP 502 for names containing a slash (such as `app.kubernetes.io/name`)
  and for the names `.` and `..`, because they require encoding.
- When Prometheus reports version 3.0.1 or newer, Meshery uses the encoded name when the
  decoder supports it. If a Unicode escape exceeds that version’s limit,
  Meshery uses the literal name when it fits in one path segment and the
  decoder preserves it. For example, when Prometheus reports 3.0.1, Meshery
  looks up `service🚀` literally. It returns HTTP 502 for `service/🚀`
  because the slash requires encoding and 3.0.1 cannot decode the emoji escape.
  Meshery also returns HTTP 502 if the decoder would change the fallback name.
- If build information is unavailable, the version is unknown, or the backend
  identifies itself as a product other than Prometheus, Meshery sends names
  such as `service.tier` literally when they form a safe path segment and
  decoding preserves the name. If decoding changes a path-safe name such as
  `U__service.tier`, Meshery returns HTTP 502 before requesting values.
  For names containing a slash and for `.` or `..`, Meshery tries the encoded
  lookup if decoding the path locally reproduces the original name. Otherwise
  it returns HTTP 502. If build information is hidden, Prometheus 3.0.0 treats
  encoded names literally. Prometheus 3.0.1 also treats `U__service_2f__1f680_`
  (the encoded form of `service/🚀`) literally because the emoji escape has
  five hex digits. In either case, the lookup can return an empty list or
  values for a different label with the encoded spelling.

For example, Meshery sends `U__6a__` literally when Prometheus reports a version
older than 3.0.1. When it reports 3.0.1 or newer, that spelling would select `6a_`, so Meshery
sends `U__U____6a____` to select the requested label. If Meshery cannot
identify the decoder, it returns HTTP 502 before requesting values for this
ambiguous name.

## Save panels

When a query is showing what you want:

1. Give the panel a **title**.
2. Choose a **visualization type** - time series, stat, gauge, or bar.
3. Optionally set a **unit** for axis/value formatting.
4. Select **Add panel**. The explorer closes on success or shows the save error.

Drafts survive list reloads and errors until dismissal or a connection switch.
Wait for a fresh list to add or remove panels. Panels stay with the connection.

## Read the grid

- The grid renders all saved panels, fetching their queries in sequential
  batches of up to 200 per request on each refresh.
- The shared **time range** picker and **refresh** controls apply to the whole grid.
- A failing panel shows its error inline without affecting the others. If a
  batch fails or returns a missing or invalid result while other queries return
  data or an error, the affected panels show "Failed to load panel data" inline
  without discarding the other results.

Meshery starts with a `GET` to `/api/v1/query` for instant queries and to
`/api/v1/query_range` for range queries, including each query in a batch. For
these queries, HTTP 414 (URI Too Long) from Prometheus or its reverse proxy
triggers one retry with the same parameters in a URL-encoded `POST` body.
Meshery closes the 414 response without reading its body. Each query has up to
30 seconds for both attempts combined, including redirects.

The initial `GET` uses standard redirect handling. For the retry, Meshery
follows 307 and 308 redirects that preserve `POST` and stay on the same host and
effective port. An omitted port is equivalent to the scheme's default port. An
HTTP-to-HTTPS upgrade on the same host can also switch from port 80 to port 443.
Meshery stops the retry if a redirect downgrades HTTPS or the resulting URL
contains user information.

If the retry fails, Meshery classifies the error based on the `POST` outcome.
An upstream 401 or 403 still means Prometheus rejected the connection's
credential. For individual queries, the API response includes the original
414 in `longDescription`. If Prometheus rejects the query itself, the message
also includes the 414 alongside Prometheus's explanation.

Each response from Prometheus is limited to 16 MiB. Larger responses return an
explicit error instead of partial JSON. If a query exceeds this limit, shorten
the time range or use more selective label matchers to return fewer series.

## Related

- [Grafana Dashboards]({{< ref "guides/telemetry/grafana-dashboards.md" >}}) -
  for browsing and rendering existing Grafana dashboards.
- [Registering a Connection](
  {{< ref "guides/infrastructure-management/registering-a-connection.md" >}})
