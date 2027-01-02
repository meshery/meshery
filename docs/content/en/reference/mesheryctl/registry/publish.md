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

Publish Meshery Models to Websites or Remote Provider

## Synopsis

Publishes metadata about Meshery Models to Websites or Remote Provider, including model and component icons by reading from a Google Spreadsheet and outputting to markdown or json format.

Each non-dry-run publish writes a .published-models.json manifest containing the sorted list of model slugs published by this command. For website -o js and absolute remote-provider paths, the manifest is written in [models-output-path]; for website -o md/mdx and relative remote-provider paths, it is resolved relative to the parent directory (../[models-output-path]).

When --prune is set, only models recorded in .published-models.json that are no longer present in the source spreadsheet are removed (along with their generated icon directories). Hand-authored pages that are not tracked in .published-models.json are preserved. On a first run when .published-models.json does not yet exist, the command seeds the manifest without deleting any existing files; pruning takes effect on subsequent runs. When --prune is omitted, previously tracked models removed from the source remain in .published-models.json so a later --prune run can still remove them.

When --dry-run is set, the command previews the models to add, update, and (with --prune) remove without writing files, deleting directories, or updating .published-models.json.

<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl registry publish [system] [google-sheet-credential] [sheet-id] [models-output-path] [imgs-output-path] [flags]

</div>
</div>
</pre> 

## Examples

Publish To System
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl registry publish [system] [google-sheet-credential] [sheet-id] [models-output-path] [imgs-output-path] -o [output-format]

</div>
</div>
</pre> 

Publish To Remote Provider
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl registry publish remote-provider GoogleCredential GoogleSheetID [repo]/meshmodels/models [repo]/ui/public/img/meshmodels

</div>
</div>
</pre> 

Publish To Website
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl registry publish website GoogleCredential GoogleSheetID [repo]/integrations [repo]/ui/public/img/meshmodels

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
      --dry-run                preview models to add, update, and remove without writing or deleting files
  -h, --help                   help for publish
      --models-dir string      path to the repository models directory used to load relationships (default: auto-detected repo models directory)
  -o, --output-format string   output format [md | mdx | js]
      --prune                  delete previously published model pages and icons that are no longer in the source data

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
