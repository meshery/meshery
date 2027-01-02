---
title: mesheryctl-design-cost
display_title: false
command: design
subcommand: cost
categories: [mesheryctl-design]
aliases:
- /reference/references/mesheryctl/design/cost/
---

# mesheryctl design cost

Estimate the monthly cost of a design file without a Meshery Server

## Synopsis

Estimate what a design costs to run each month, from its CPU, memory and storage
requests and a price file you provide. The estimate runs offline and needs no Meshery
Server or cluster. Meshery ships no cloud prices.

The price file must include all four fields. Prices must be zero or greater; a zero
price is allowed:

    currency: USD
    cpuCoreMonth: 20
    memoryGiBMonth: 3
    storageGiBMonth: 0.10

The command reads a Meshery design file the same way as design lint, including
resolving $(#ref...) values. Requests are counted as Kubernetes does: a request
defaults to its limit, and init containers are taken into account. Pod overhead set
in the design is added. CPU and memory are multiplied by replicas. Storage comes from
PersistentVolumeClaims and StatefulSet volume claim templates. DaemonSets run once per
node, so they are priced only with --nodes.

Components with no CPU, memory, or storage requests are listed as skipped and are not
counted as free. Components with some missing resource requests are listed as
incomplete, and their estimates omit those resources. Jobs and CronJobs are listed as
skipped because they have no fixed monthly cost, and ignored components because Meshery
does not deploy them. Other unsupported component kinds are reported separately. The
estimate does not cover autoscaling, network traffic, managed cloud services or
discounts.

Missing or negative prices are errors. With --max-monthly, the command prints the
estimate and exits 1 when the total is above that amount; otherwise it exits 0.
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl design cost [file] [flags]

</div>
</div>
</pre> 

## Examples

Estimate the monthly cost of a design file
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl design cost design.yaml --prices prices.yaml

</div>
</div>
</pre> 

Exit 1 when the total is above a monthly budget, for CI
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl design cost design.yaml --prices prices.yaml --max-monthly 50

</div>
</div>
</pre> 

Price DaemonSets for a cluster of 3 nodes
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl design cost design.yaml --prices prices.yaml --nodes 3

</div>
</div>
</pre> 

Print the estimate as JSON
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl design cost design.yaml --prices prices.yaml --output-format json

</div>
</div>
</pre> 

## Options

<pre class='codeblock-pre'>
<div class='codeblock'>
  -h, --help                   help for cost
      --max-monthly float      (optional) exit 1 when the monthly total is above this amount
      --nodes int              (optional) number of cluster nodes, to price DaemonSets
  -o, --output-format string   (optional) format to display in [table|json] (default "table")
      --prices string          path to the YAML price file (required)

</div>
</pre>

## Options inherited from parent commands

<pre class='codeblock-pre'>
<div class='codeblock'>
      --config string   path to config file (default "~/.meshery/config.yaml")
  -t, --token string    Path to token file default from current context
  -v, --verbose         verbose output

</div>
</pre>

## See Also

Go back to [command reference index]({{< ref "reference/mesheryctl/_index.md" >}}), if you want to add content manually to the CLI documentation, please refer to the [instruction]({{< ref "project/contributing/cli/cli.md#documenting" >}}) for guidance.
