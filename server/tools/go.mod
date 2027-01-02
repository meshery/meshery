module github.com/meshery/meshery/server/tools

go 1.26.4

// kin-openapi must stay on the same version as the root go.mod, so the parity
// phase compares the kin-openapi the server actually runs. TestKinOpenAPIVersionMatchesServer
// in schemaparity checks this.
require (
	github.com/getkin/kin-openapi v0.149.0
	github.com/qri-io/jsonschema v0.2.1
	github.com/stretchr/testify v1.12.1
)

require (
	github.com/go-openapi/jsonpointer v0.22.5 // indirect
	github.com/go-openapi/swag/jsonname v0.25.5 // indirect
	github.com/kr/pretty v0.3.1 // indirect
	github.com/oasdiff/yaml v0.1.1 // indirect
	github.com/oasdiff/yaml3 v0.0.14 // indirect
	github.com/qri-io/jsonpointer v0.1.1 // indirect
	github.com/santhosh-tekuri/jsonschema/v6 v6.0.3 // indirect
	go.yaml.in/yaml/v3 v3.0.5 // indirect
	golang.org/x/text v0.14.0 // indirect
)
