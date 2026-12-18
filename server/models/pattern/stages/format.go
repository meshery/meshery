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
		// Exclude ignored components before resolving references and validating
		// the design. Both deployment and dry run start here.
		data.declared = data.Pattern.Components
		patterns.ProcessComponentStatus(data.Pattern)
		fmt.Println("Deprettifying the pattern file")
		for _, component := range data.Pattern.Components {
			component.Configuration = core.Format.DePrettify(component.Configuration, false)
		}

		if next != nil {
			next(data, nil)
		}
	}
}
