package policies

// stringSliceToInterface converts []string to []any.
func stringSliceToInterface(ss []string) []any {
	result := make([]any, len(ss))
	for i, s := range ss {
		result[i] = s
	}
	return result
}
