package design

import "flag"

var (
	update          = flag.Bool("update", false, "update golden files")
	invalidFilePath = "/invalid/path/design.yaml"
)

func resetVariables() {
	skipSave = false
	designFile = ""
	file = ""
	designViewFlagsProvided = designViewFlags{
		OutputFormat: "yaml",
	}
	sourceType = ""
	designDeployFlags = cmdDesignDeployFlags{}
	designDeployOpts = designDeployOptions{}
	designApplyOpts = designDeployOptions{}
	designUndeployOpts = designDeployOptions{}
}
