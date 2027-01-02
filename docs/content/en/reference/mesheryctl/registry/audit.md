---
title: mesheryctl-registry-audit
display_title: false
command: registry
subcommand: audit
categories: [mesheryctl-registry]
aliases:
- /reference/references/mesheryctl/registry/audit/
---

# mesheryctl registry audit

Audit registry definitions for drift from the spreadsheet

## Synopsis

Compare spreadsheet-backed models, components, and relationships in the
repository with their source definitions in the Meshery Integrations spreadsheet.

The audit normalizes JSON formatting (whitespace and key order) before comparing.
It reports entries that are out of sync, expected definitions missing from the
repository, and repository files that changed without a matching spreadsheet row.

Run with --changed-files in CI to audit only the files changed by a pull request.
Pass --sync to apply a one-way GitHub-to-spreadsheet update for existing rows;
sync never modifies repository files and never creates or deletes spreadsheet rows.

<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl registry audit [flags]

</div>
</div>
</pre>

## Examples

Audit the repository against the Meshery Integrations spreadsheet
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl registry audit --spreadsheet-id "1DZHnzxYWOlJ69Oguz4LkRVTFM79kC2tuvdwizOJmeMw" --spreadsheet-cred "$CRED"

</div>
</div>
</pre>

Audit only the files changed by a pull request
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
git -c core.quotePath=false diff --no-renames --name-only origin/master...HEAD -- models > changed.txt
mesheryctl registry audit --spreadsheet-id "1DZHnzxYWOlJ69Oguz4LkRVTFM79kC2tuvdwizOJmeMw" --spreadsheet-cred "$CRED" --changed-files changed.txt

</div>
</div>
</pre>

Audit against locally exported spreadsheet CSVs without network access
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl registry audit --directory ./sheet-csv

</div>
</div>
</pre>

Apply the repository values to existing rows of the spreadsheet (one-way sync)
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl registry audit --spreadsheet-id "1DZHnzxYWOlJ69Oguz4LkRVTFM79kC2tuvdwizOJmeMw" --spreadsheet-cred "$CRED" --sync

</div>
</div>
</pre>

## Options

<pre class='codeblock-pre'>
<div class='codeblock'>
      --changed-files string      file containing repo-relative changed paths (one per line) to scope the audit
  -d, --directory string          directory containing Models, Components, and Relationships CSV exports
      --format string             output format: text or json (default "text")
  -h, --help                      help for audit
  -i, --input string              path to the models directory (default: repository models directory)
  -m, --model string              audit only the named model
      --spreadsheet-cred string   base64-encoded Google service account credential with access to the spreadsheet
      --spreadsheet-id string     Google Spreadsheet ID of the registry spreadsheet
      --sync                      apply one-way GitHub-to-spreadsheet updates for drift entries (requires spreadsheet credentials)

</div>
</pre>

## Options inherited from parent commands

<pre class='codeblock-pre'>
<div class='codeblock'>
      --config string   path to config file (default "~/.meshery/config.yaml")
  -v, --verbose         verbose output

</div>
</pre>

## See Also

Go back to [command reference index]({{< ref "reference/mesheryctl/_index.md" >}}), if you want to add content manually to the CLI documentation, please refer to the [instruction]({{< ref "project/contributing/cli/cli.md#documenting" >}}) for guidance.
