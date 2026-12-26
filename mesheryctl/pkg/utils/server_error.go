package utils

import (
	"encoding/json"
	"strings"
	"unicode"

	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/pkg/errors"
)

// serverErrorBody is the JSON Meshery Server answers a failed request with
// (WriteMeshkitError in server/models/httputil). Only error is always set.
type serverErrorBody struct {
	Error                string   `json:"error"`
	Code                 string   `json:"code"`
	ProbableCause        []string `json:"probableCause"`
	SuggestedRemediation []string `json:"suggestedRemediation"`
	LongDescription      []string `json:"longDescription"`
}

// parseServerError decodes a failed response's body. ok is false for a body
// that is not Meshery Server's error JSON, such as plain text from a proxy.
func parseServerError(body []byte) (parsed serverErrorBody, ok bool) {
	if err := json.Unmarshal(body, &parsed); err != nil {
		return serverErrorBody{}, false
	}
	return parsed, printable(parsed.Error) != ""
}

// message returns what went wrong on one line: the error, its details when
// they add something, and the code to look up in the error reference.
func (b serverErrorBody) message() string {
	message := printable(b.Error)
	if details := printable(b.LongDescription...); details != "" && details != message {
		message = strings.TrimRight(message, ".:") + ": " + details
	}
	if code := printable(b.Code); code != "" {
		message += " (" + code + ")"
	}
	return message
}

// errFromServer builds the error for a failed response from its body. newError
// gets the server's message, or the body as it is when that is not Meshery
// Server's error JSON. The server's probable cause and remediation replace the
// generic ones newError sets.
func errFromServer(body []byte, newError func(message string) error) error {
	parsed, ok := parseServerError(body)
	if !ok {
		return newError(string(body))
	}

	err := newError(parsed.message())
	var meshkitErr *meshkiterrors.Error
	if !errors.As(err, &meshkitErr) {
		return err
	}
	// One entry each: MeshKit joins entries with "." and no space.
	if cause := printable(parsed.ProbableCause...); cause != "" {
		meshkitErr.ProbableCause = []string{cause}
	}
	if remedy := printable(parsed.SuggestedRemediation...); remedy != "" {
		meshkitErr.SuggestedRemediation = []string{remedy}
	}
	return err
}

// printable joins parts with spaces and drops control characters. Decoding
// JSON turns \u001b into a real escape character, which could otherwise
// rewrite what the terminal shows.
func printable(parts ...string) string {
	joined := strings.Map(func(r rune) rune {
		switch {
		case unicode.IsSpace(r):
			return ' '
		case unicode.IsControl(r), unicode.Is(unicode.Cf, r):
			return -1
		}
		return r
	}, strings.Join(parts, " "))
	return strings.Join(strings.Fields(joined), " ")
}
