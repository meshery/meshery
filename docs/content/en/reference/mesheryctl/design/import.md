---
title: mesheryctl-design-import
display_title: false
command: design
subcommand: import
categories: [mesheryctl-design]
aliases:
- /reference/references/mesheryctl/design/import/
---

# mesheryctl design import

Import a Meshery design

## Synopsis


		Import Helm Charts, Kubernetes Manifest, Docker Compose or Meshery designs by passing
		remote URL or local file system path to the file.
		When the server returns the saved design, component and relationship counts are printed to stderr.

		The --source-type (-s) flag is deprecated and accepted only for backward compatibility:
		its value is ignored and the source type is detected automatically. It will be removed in
		a future release.

		YAML files and Meshery Design JSON files are accepted. Helm charts are
		accepted as TGZ archives, and Meshery Design OCI images as TAR archives.
		A gzip-compressed design archive (.tar.gz) is not supported; export it as
		a plain TAR with 'mesheryctl design export --type oci'. ZIP archives are
		supported for Kustomize packages.

		The legacy 'mesheryctl app import' command is no longer available. Use this command to
		import a Docker Compose application as a design.

		If you are providing remote URL, it should be a direct URL to a downloadable file.
		For example, if the file is stored on GitHub, the URL should be 'https://raw.githubusercontent.com/path-to-file'.
	
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl design import [flags]

</div>
</div>
</pre> 

## Examples

Import design manifest
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl design import -f [file/URL] -n [name]

</div>
</div>
</pre> 

Import a Docker Compose application
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl design import -f docker-compose.yaml -n my-app

</div>
</div>
</pre> 

Import a Kubernetes manifest
<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl design import -f deployment.yaml -n my-app

</div>
</div>
</pre> 

<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl design import -f design.tar

</div>
</div>
</pre> 

<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl design import -f design.yml -n design-name

</div>
</div>
</pre> 

## Options

<pre class='codeblock-pre'>
<div class='codeblock'>
  -f, --file string   Path/URL to design file
  -h, --help          help for import
  -n, --name string   Name for the design file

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
