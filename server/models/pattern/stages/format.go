package stages

import (
	"fmt"

	"github.com/meshery/meshery/server/models/pattern/core"
	"github.com/meshery/meshkit/models/patterns"
)

// Format - Format stage performs de-prettification of the pattern file
func Format() ChainStageFunction {
	return func(data *Data, err error, next ChainStageNextFunction) {
		if err != nil {
			next(data, err)
			return
		}
		fmt.Println("Deprettifying the pattern file")
		for _, component := range data.Pattern.Components {
			component.Configuration = core.Format.DePrettify(component.Configuration, false)
		}

		// Undeploy can refer to a normalized field in an ignored component.
		// Keep the original positions for lookups, then filter the execution set.
		data.declared = data.Pattern.Components
		patterns.ProcessComponentStatus(data.Pattern)

		if next != nil {
			next(data, nil)
		}
	}
}
