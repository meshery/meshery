package stages

// import "github.com/meshery/meshery/server/models/pattern/patterns"

const DryRunResponseKey = "dryRunResponse"

// DryRun returns the ChainStageFunction that performs the dry-run stage in the pattern processing chain.
// There are two types of errors here:
// 1. Error while performing the Dry Run (when the DryRun request could not be sent)
// 2. Errors in Dry Run (when the Dry Run request was performed successfully but there are errors in the Object sent for DryRun)
// We are not considering #2 as an error. #2 is treated as the Response of the Dry Run.
// DryRun stage does not terminate the whole chain when an error of type #2 is encountered, it rather
// stores that information in the `Other` placeholder for future use.
// This is in contrast with the Validation stage where the Validation errors terminate the chain.
func DryRun(prov ServiceInfoProvider, act ServiceActionProvider) ChainStageFunction {
	return func(data *Data, err error, next ChainStageNextFunction) {
		if err != nil {
			act.Terminate(err)
			return
		}

		// Only filtering an ignored component calls for checking the
		// remaining dependencies before running the simulation.
		if len(ignoredComponents(data.declared)) == 0 {
			processAnnotations(data.Pattern)
		} else if _, err := executionPlan(data, prov.IsDelete()); err != nil {
			act.Terminate(err)
			return
		}

		resp, err := act.DryRun(data.Pattern.Components)
		if err != nil {
			act.Terminate(err)
			return
		}
		data.Lock.Lock()
		if data.Other == nil {
			data.Other = make(map[string]interface{})
		}
		data.Other[DryRunResponseKey] = resp
		data.Lock.Unlock()
		if next != nil {
			next(data, err)
		}
	}
}
