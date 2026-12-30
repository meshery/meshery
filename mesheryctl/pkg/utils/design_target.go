package utils

import (
	"regexp"
	"sort"
	"strings"
)

// ResolveDesignTarget resolves a design for delete and undeploy.
// Order: full ID, then exact name (spaces kept), then ID prefix.
// A name prefix never matches. isID is false when nothing was resolved.
func ResolveDesignTarget(baseURL, target string) (string, bool, error) {
	trimmed := strings.TrimSpace(target)
	if trimmed == "" {
		return ValidId(baseURL, target, "pattern")
	}
	names, err := getNameIDs(baseURL, "pattern", "")
	if err != nil {
		return "", false, err
	}
	for _, ids := range names {
		for _, id := range ids {
			if strings.EqualFold(id, trimmed) {
				return id, true, nil
			}
		}
	}

	ids := names[target]
	if len(ids) > 1 {
		return "", false, ErrDuplicateName(target, ids)
	}
	if len(ids) == 1 {
		// Read again before a destructive call, so a changed list stops it.
		again, err := getNameIDs(baseURL, "pattern", "")
		if err != nil {
			return "", false, err
		}
		if len(again[target]) != 1 || again[target][0] != ids[0] {
			return "", false, ErrIDLookupUnstable(int64(len(again[target])))
		}
		return ids[0], true, nil
	}
	// Match ID prefixes in the same list, with the input's spaces kept.
	var matches []string
	for _, ids := range names {
		for _, id := range ids {
			if strings.HasPrefix(id, target) {
				matches = append(matches, id)
			}
		}
	}
	sort.Strings(matches)
	if len(matches) > 1 {
		return "", false, ErrAmbiguousID(target, matches)
	}
	if len(matches) == 1 {
		return matches[0], true, nil
	}
	return target, designUUID.MatchString(target), nil
}

var designUUID = regexp.MustCompile("^[a-fA-F0-9]{8}-[a-fA-F0-9]{4}-4[a-fA-F0-9]{3}-[89aAbB][a-fA-F0-9]{3}-[a-fA-F0-9]{12}$")
