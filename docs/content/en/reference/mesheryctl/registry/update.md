---
title: mesheryctl-registry-update
display_title: false
command: registry
subcommand: update
categories: [mesheryctl-registry]
aliases:
- /reference/references/mesheryctl/registry/update/
---

# mesheryctl registry update

Update the registry with latest data.

## Synopsis

Updates component metadata (SVGs, shapes, styles and other) from a Google Spreadsheet, and can export or sync committed relationship definitions from models/ back into the Relationships tab.

<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl registry update [flags]

</div>
</div>
</pre> 

## Examples

Update models from Meshery Integration Spreadsheet
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl registry update --spreadsheet-id [id] --spreadsheet-cred "$CRED" -i [path to the directory containing models].

</div>
</div>
</pre> 

Updating models in the meshery/meshery repository based on the spreadsheet
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl registry update --spreadsheet-id 1DZHnzxYWOlJ69Oguz4LkRVTFM79kC2tuvdwizOJmeMw --spreadsheet-cred "$CRED"

</div>
</div>
</pre> 

Updating models and syncing committed relationship definitions into the spreadsheet
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl registry update --spreadsheet-id 1DZHnzxYWOlJ69Oguz4LkRVTFM79kC2tuvdwizOJmeMw --spreadsheet-cred "$CRED" --sync-relationships

</div>
</div>
</pre> 

Exporting committed relationship definitions to CSV locally without spreadsheet credentials
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl registry update --export-relationships-csv /tmp/relationships.csv -i ./models

</div>
</div>
</pre> 

Updating models in the meshery/meshery repository based on flag
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl registry update --spreadsheet-id 1DZHnzxYWOlJ69Oguz4LkRVTFM79kC2tuvdwizOJmeMw --spreadsheet-cred "$CRED" --model "[model-name]"

</div>
</div>
</pre> 

## Options

<pre class='codeblock-pre'>
<div class='codeblock'>
      --dry-run                           preview relationship sync actions without modifying component files or the Google Spreadsheet
      --export-relationships-csv string   export committed relationship definitions to a CSV file (works without spreadsheet credentials)
  -h, --help                              help for update
  -i, --input string                      relative or absolute input path to the models directory; when unset, the repo-root models directory is auto-detected (models from the repo root, ../models from a subdirectory) (default "./models")
  -m, --model string                      specific model name to be generated
      --relationships-csv string          path to an existing Relationships CSV file to deduplicate against during offline --export-relationships-csv or --sync-relationships --dry-run (cannot be used with --spreadsheet-id/--spreadsheet-cred)
      --spreadsheet-cred string           base64 encoded credential to download the spreadsheet
      --spreadsheet-id string             spreadsheet ID for the integration spreadsheet
      --sync-relationships                sync committed relationship definitions from the models directory into the Relationships tab of the Google Spreadsheet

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
