---
title: mesheryctl-relationship-generate
display_title: false
command: relationship
subcommand: generate
categories: [mesheryctl-relationship]
aliases:
- /reference/references/mesheryctl/relationship/generate/
---

# mesheryctl relationship generate

Generate relationships documents

## Synopsis

Generate relationships documents from the repository models directory, a CSV file, or a Google Spreadsheet.
	
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl relationship generate [flags]

</div>
</div>
</pre> 

## Examples

Generate relationships documents from the repository models directory
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl relationship generate --models-dir ./models

</div>
</div>
</pre> 

Generate relationships documents from a CSV file
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl relationship generate --file &lt;path-to-relationships.csv&gt;

</div>
</div>
</pre> 

Generate relationships documents with a custom output path
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl relationship generate --file &lt;path-to-relationships.csv&gt; --output &lt;path-to-output.json&gt;

</div>
</div>
</pre> 

Generate relationships documents from a Google Spreadsheet
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl relationship generate --spreadsheet-id [Spreadsheet ID] --spreadsheet-cred $CRED

</div>
</div>
</pre> 

## Options

<pre class='codeblock-pre'>
<div class='codeblock'>
  -f, --file string               path to the relationships CSV file
  -h, --help                      help for generate
  -d, --models-dir string         path to the repository models directory containing relationship definitions
  -o, --output string             path to the output JSON file (default: docs/data/RelationshipsData.json in the repository root)
      --spreadsheet-cred string   base64 encoded credential to download the spreadsheet
      --spreadsheet-id string     spreadsheet ID for the integration spreadsheet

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
