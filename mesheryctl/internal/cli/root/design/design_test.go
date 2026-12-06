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
	sourceType = ""
	designDeployFlags = cmdDesignDeployFlags{}
	designViewFlagsProvided = designViewFlags{
		OutputFormat: "yaml",
	}
}
