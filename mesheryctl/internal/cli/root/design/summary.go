package design

import (
	"fmt"
	"strconv"

	"gopkg.in/yaml.v3"
)

// designSummary describes only collections present in the saved design. An
// omitted field can mean a legacy file or a partial response, not an empty list.
func designSummary(file string) string {
	var fields map[string]yaml.Node
	if file == "" || yaml.Unmarshal([]byte(file), &fields) != nil {
		return ""
	}
	_, hasComponents := fields["components"]
	_, hasRelationships := fields["relationships"]
	if !hasComponents && !hasRelationships {
		return ""
	}
	counts := [2]string{"not provided", "not provided"}
	for i, key := range []string{"components", "relationships"} {
		field, ok := fields[key]
		if !ok {
			continue
		}
		switch {
		case field.Kind == yaml.SequenceNode:
			counts[i] = strconv.Itoa(len(field.Content))
		case field.Tag == "!!null":
			counts[i] = "0"
		default:
			return ""
		}
	}
	summary := fmt.Sprintf("Components: %s, Relationships: %s", counts[0], counts[1])
	if counts[0] == "0" {
		summary += "\nNo components were found in the saved design. Check the source file and the source type used for import."
	}
	return summary
}
