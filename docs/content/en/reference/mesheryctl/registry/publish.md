---
title: mesheryctl-registry-publish
display_title: false
command: registry
subcommand: publish
categories: [mesheryctl-registry]
aliases:
- /reference/references/mesheryctl/registry/publish/
---

# mesheryctl registry publish

Publish registry data to a website or remote provider

## Synopsis

Publishes registry data from a Google Spreadsheet to a website or remote provider. The target must be `meshery`, `remote-provider`, or `website`; direct publishing to Meshery is recognized but currently unsupported. For website publishing, `-o` is required and selects `md`, `mdx`, or `js` output. Website `md` and `js` output includes model, component, and relationship metadata; `mdx` output includes model and component data. Remote-provider publishing writes each model definition to `<model-name>/model.json` and writes model and component icons to the supplied output paths. For remote-provider and website `md` or `mdx` publishing, relative model and icon paths resolve from the parent of the current working directory. For website `js` publishing, image paths use that parent-relative base, while `data.js` and collection Markdown paths derive from the models output path relative to the current working directory.

<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl registry publish [meshery|remote-provider|website] [google-sheet-credential] [sheet-id] [models-output-path] [imgs-output-path] [flags]

</div>
</div>
</pre> 

## Examples

Publish To Remote Provider
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl registry publish remote-provider [google-sheet-credential] [sheet-id] [models-output-path] [imgs-output-path]

</div>
</div>
</pre> 

From `/home/alice/project`, these paths keep both output roots under that project: model definitions in `/home/alice/project/models` and icons in `/home/alice/project/assets/images`.
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl registry publish remote-provider GoogleCredential GoogleSheetID project/models project/assets/images

</div>
</div>
</pre> 

Publish To Website
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl registry publish website GoogleCredential GoogleSheetID [models-output-path] [imgs-output-path] -o [md|mdx|js]

</div>
</div>
</pre> 

Publishing to meshery docs
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
cd docs;

</div>
</div>
</pre> 

<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl registry publish website "$CRED" 1DZHnzxYWOlJ69Oguz4LkRVTFM79kC2tuvdwizOJmeMw docs/pages/integrations docs/assets/img/integrations -o md

</div>
</div>
</pre> 

Publishing to mesheryio site
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl registry publish website "$CRED" 1DZHnzxYWOlJ69Oguz4LkRVTFM79kC2tuvdwizOJmeMw meshery.io/integrations meshery.io/assets/images/integration -o js

</div>
</div>
</pre> 

Publishing to any website
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl registry publish website "$CRED" 1DZHnzxYWOlJ69Oguz4LkRVTFM79kC2tuvdwizOJmeMw path/to/models path/to/icons -o mdx

</div>
</div>
</pre> 

## Options

<pre class='codeblock-pre'>
<div class='codeblock'>
  -h, --help                   help for publish
  -o, --output-format string   website output format [md | mdx | js] (required for website publishing)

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
