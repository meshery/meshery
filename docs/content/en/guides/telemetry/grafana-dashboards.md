---
title: Grafana Dashboards
description: >-
  Browse, pin, and render your existing Grafana dashboards inside Meshery using a
  registered Grafana connection.
categories: [performance]
weight: 10
---

The **Telemetry → Charts** view lets you find your existing Grafana dashboards
and render their panels directly inside Meshery, using data proxied securely
through the Meshery server. Nothing is re-built or re-modeled - Meshery reads
the same dashboards you have in Grafana and draws their panels natively.

## Prerequisites

- A registered **Grafana**
  [Connection]({{< ref "concepts/logical/connections/index.md" >}}) in the
  **Connected** state, with a
  [Credential]({{< ref "concepts/logical/credentials.md" >}}) holding a Grafana
  API key or service-account token. See
  [Telemetry prerequisites]({{< ref "guides/telemetry/_index.md" >}}).

## Open the Charts view

1. In the Meshery navigation, expand **Telemetry** and select **Charts**.
2. Use the **connection picker** to choose the Grafana connection you want to
   view.
3. Check the **connection status** indicator - it pings Grafana and reports
   whether it is reachable, along with the detected Grafana version. Clicking a
   Grafana connection's status chip on the
   [Connections]({{< ref "concepts/logical/connections/index.md" >}}) page also
   pings it and raises a notification with the result.

## Browse and pin dashboards

1. Open the **dashboard library** (the board browser) and search for a dashboard
   by name.
2. Select a dashboard to render it. Meshery loads the dashboard definition,
   resolves its template variables and datasources, and draws each panel.
3. Use **Add** (pin) to keep a dashboard handy. Pinned dashboards appear in your
   Charts view every time you return.
4. Use **Remove** (unpin) to take a dashboard out of the pinned list.

Pinned dashboards are stored on the Grafana connection itself, so they persist
and are available wherever that connection is used.
Pin and unpin controls wait for the selected connection’s saved list to load.
Saved-list reads time out after 60 seconds. If a read fails or times out, use
**Retry** before editing. A successful empty list still allows the first
dashboard to be pinned.
For saved lists containing blank dashboard UIDs, **Repair saved dashboards**
asks for confirmation before removing only those invalid entries. Valid pins
are preserved; a changed list requires confirmation again.
Editing also waits during list refreshes and until each save’s fresh read
completes, including when you leave and return to Charts.
The dashboard library remains available for browsing while pin edits are disabled.

## Render and read panels

- Meshery follows the dashboard's grid and renders panels as native
  time-series charts or stat values. Panels from a collapsed Grafana row
  appear together and keep their relative spacing even if their saved vertical
  positions are stale. When a collapsed row with panels has no saved header
  position, Meshery uses the saved panel order and leaves one grid row between
  the end of the preceding content and the start of that group. Empty row
  separators take up no space. Meshery moves later panels down as needed.
- In Grafana stat panels in Calculate mode, Meshery applies a single saved
  Minimum, Maximum, Last, or Last (not null) calculation to each float-only
  series with samples returned by range queries. Samples of `3 → 0 → 3` show
  `0` for Minimum and `3` for Last.
  Minimum, Maximum, and Last (not null) skip `NaN` samples. If the result is
  `NaN`, Meshery displays a dash. Signed infinities display as `+∞` or `−∞`.
  Meshery treats a legacy target saved with `range: false` and no `instant`
  flag as a Range query.
  An active transformation or any visible, nonblank query saved in Instant or
  Both mode makes the panel's saved calculation unsupported, even if that
  query's datasource cannot be resolved. Other calculations, multiple
  calculations, field filters, and All values mode are also unsupported.
  The unsupported calculation message appears even when a successful query
  returns no samples. Calculate mode without a saved calculation keeps the
  single latest-sample display.
- Grafana panels, saved Prometheus panels, and Prometheus query previews show
  a notice when a range result contains native histogram samples. Meshery
  excludes the entire affected series from charts and stat calculations,
  including any float samples in that series. When a successful result has no
  samples from float-only series, the notice replaces the empty-result message.
  Displayed float-only series set the time range. Line and area charts show
  gaps at excluded sample timestamps inside that range where a displayed
  series has no sample. Bar charts use timestamps from displayed series only.
- Meshery skips hidden Prometheus queries and keeps visible queries in their
  saved order. Boards with more than 200 visible queries load in batches.
  A panel stays on the dashboard even when all its queries are hidden.
- In saved Prometheus legend templates, `{{label}}` displays the value of a
  label returned for each series. Keys can contain hyphens, Unicode characters,
  or internal single braces, as in `{{service-name}}`, `{{地域}}`, and
  `{{地域{区}名}}`. Meshery checks the text inside `{{` and `}}` exactly as
  written first, so surrounding full-width spaces can be part of a key. If no
  key matches, Meshery trims surrounding whitespace and tries again, unless the
  trimmed text contains a carriage return or line feed. A key with an internal
  line break requires an exact match. Missing placeholders containing only ASCII
  letters, digits, underscores, or dots after trimming render as empty text.
  Other unmatched placeholders stay visible.
- A shared **time range** picker (last 5 minutes up to last 7 days) applies to
  every panel; use **Refresh** to reload on demand or set an auto-refresh
  interval.
- Before sending a panel query, Meshery waits for the connection's datasource
  catalog and expands Grafana time macros such as `$__rate_interval`. Datasource
  variables, including those constrained through `$dsType`, resolve within the
  datasource type the query requires. When that type cannot be determined or no
  datasource of it exists, the panel reports the error instead of querying a
  datasource of another type. If the catalog fails to load, Charts shows the
  error and a **Retry** control instead of treating the catalog as empty.
- For **template variables** such as `$job`, Meshery uses the saved selection.
  A text box saved as an empty string inserts no characters. For example, in a
  label matcher, `$job${suffix}_blue` becomes `api_blue` when `job` is saved as
  `api` and the `suffix` text box is saved as an empty string.
  Meshery discards empty strings from saved selections for other variable types.
  Meshery uses a **Custom all value** only when **All** is first in the original
  saved selection. Otherwise it ignores **All**, uses the single remaining value,
  or joins multiple selections as regex alternatives, escaping each to match
  literally. If no selection remains, Meshery uses `.*`.
  A saved value can reference other variables in any declaration order. With
  `alias` saved as `api.v1${suffix}`, `job="$alias"` becomes `job="api.v1"`
  when the `suffix` text box is saved as an empty string. With no saved
  `suffix` selection, the matcher becomes `job=~"api\\.v1.*"`, with a literal
  dot in `api.v1`. An explicit regex matcher such as `job=~"$alias"` expands
  to `job=~"api.v1.*"` in that case, where the dot in `api.v1` is a wildcard.
  A single saved text box value such as `east|west` also stays literal in an
  exact matcher. For example, with that value saved for `suffix`, `job="$alias"`
  becomes `job="api.v1east|west"`.
  Inside a `label_replace` replacement string, Meshery escapes quotes,
  backslashes, and line feeds for `"` and `'` delimiters (preserving hex,
  Unicode, and octal escapes after an odd number of backslashes) in ordinary
  variable values, single-value selections referenced by Custom all values, and
  repeated cyclic references. It resolves variable references before escaping
  or checking for embedded backticks, preserves outer delimiters supplied by
  inner or split Custom all values, and avoids double-escaping multi-value
  selections. Raw backtick-quoted replacements preserve literal line feeds, and
  an embedded backtick in one (including Custom all values) fails that target
  with an error instead of breaking the dashboard.
- For exact label matchers, a plain Custom all value such as `api.v1` keeps `=`
  or `!=`. Values with regex operators such as `prod-.*` use `=~` or `!~`. Fixed
  text around the variable still matches literally, including in matchers with
  PromQL comments. Single-value selections referenced by a Custom all value also
  match literally: Meshery escapes quotes, backslashes (including escape-like
  sequences such as `\x22`), and line feeds verbatim in `"` and `'` exact
  matchers, escapes them as literal regex text when the matcher upgrades to `=~`
  or `!~`, and leaves backtick-quoted matchers unescaped except for those
  upgraded literal segments, failing that target with an error if interpolation
  leaves an embedded backtick in the resolved raw string (including `=~`, `!~`,
  upgraded Custom all values, backtick-quoted label names, and unquoted
  matcher values and label names when an interpolated value or the combined
  result is wrapped in backticks).
- A **Custom all value** can also reference other variables. If a reference
  forms a cycle, expansion stops at the repeated variable. For
  example, if `region` contains `$primary` and `eu`, and `primary` is `us`, then
  `$region` inside the custom value expands to `{us,eu}`. Use `${region:regex}`
  to match either region as `(us|eu)`.
- If a query fails or its result is missing, the panel displays available
  float-only data alongside “Some panel queries failed.” and the error detail,
  including every distinct target datasource- or expression-resolution error.
  “Grafana variable expansion exceeds the query limit” identifies a
  target that exceeded the limit while expanding saved variables. The limit
  counts references in Custom all values even when they point to unset variables
  or repeat a variable in a cycle. It also covers `label_replace` replacement
  strings and the extra escaping added when an exact matcher becomes a regex
  matcher. An unsupported stat panel with available points shows its calculation
  message alongside that warning.
  If a query fails and the panel has no samples from a float-only series, it
  shows the full query error when available, or “Failed to load panel data”
  otherwise. This error takes precedence over the calculation message in that
  state.

Meshery keeps the first result for each dashboard UID in the order Grafana
returns them. Grafana paginates a live catalog, so changes between page requests
can shift a matching dashboard into an already-read page and leave it out of
the results.

Successful dashboard search pages share a 16 MiB limit, including any final
empty page. A failed search response has its own 16 MiB limit. If any page fails
or the search exceeds its limit, Meshery returns an error without partial
results. If the search exceeds its limit, narrow the dashboard name filter.
Other Grafana requests, including datasource queries, have a 16 MiB limit per
response. If a panel's query exceeds the limit, shorten the time range or use
more selective label matchers to return fewer series.

{{% alert title="Rendering model" color="info" %}}
Meshery renders panels by querying Grafana's datasource proxy server-side and
drawing the results itself. It does not embed Grafana's own UI, so you do not
need browser-side access to Grafana - only the Meshery server needs to reach it.
{{% /alert %}}

## Related

- [Prometheus Metrics]({{< ref "guides/telemetry/prometheus-metrics.md" >}}) -
  for exploring raw Prometheus metrics and saving your own PromQL panels.
- [Registering a Connection]({{< ref
  "guides/infrastructure-management/registering-a-connection.md" >}})
