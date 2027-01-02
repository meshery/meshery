---
title: mesheryctl-eks-get-token
display_title: false
command: eks
subcommand: get-token
categories: [mesheryctl-eks]
aliases:
- /reference/references/mesheryctl/eks/get-token/
---

# mesheryctl eks get-token

Return a Kubernetes exec credential for a provisioned EKS cluster

<pre class='codeblock-pre'>
<div class='codeblock'>
<div class='clipboardjs'>
mesheryctl eks get-token [flags]

</div>
</div>
</pre> 

## Options

<pre class='codeblock-pre'>
<div class='codeblock'>
      --cluster-id string       Local EKS cluster ID on Outposts
      --cluster-name string     Regional EKS cluster name
      --cluster-sha256 string   Fingerprint of the provisioned EKS cluster
  -h, --help                    help for get-token
      --profile string          Shared AWS profile
      --region string           AWS signing region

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
