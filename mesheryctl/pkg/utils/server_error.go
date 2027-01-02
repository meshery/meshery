package utils

import (
	"encoding/json"
	"strings"
	"unicode"
	"unicode/utf8"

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

// maxServerErrorBytes bounds how much of a failed response an error shows.
const maxServerErrorBytes = 4096

// serverError is an error that carries Meshery Server's own advice, so that a
// command wrapping it can keep that advice (see WithServerAdvice).
type serverError struct {
	err           error
	cause, remedy string
}

func (e *serverError) Error() string { return e.err.Error() }

func (e *serverError) Unwrap() error { return e.err }

// errFromServer builds the error for a failed response from its body. newError
// gets the server's message, or the body itself when that is not Meshery
// Server's error JSON. The server's probable cause and remediation replace the
// generic ones newError sets. The three share maxServerErrorBytes.
func errFromServer(body []byte, newError func(message string) error) error {
	parsed, ok := parseServerError(body)
	if !ok {
		message, _ := truncate(stripControl(string(body)), maxServerErrorBytes)
		return newError(message)
	}

	message, left := truncate(parsed.message(), maxServerErrorBytes)
	remedy, left := truncate(printable(parsed.SuggestedRemediation...), left)
	cause, _ := truncate(printable(parsed.ProbableCause...), left)
	return WithServerAdvice(newError(message), &serverError{cause: cause, remedy: remedy})
}

// WithServerAdvice returns err with the probable cause and remediation Meshery
// Server sent with cause, for a command that wraps a failed request in its own
// error. Advice the server did not send stays as err has it.
func WithServerAdvice(err, cause error) error {
	var advice *serverError
	if !errors.As(cause, &advice) || (advice.cause == "" && advice.remedy == "") {
		return err
	}
	var meshkitErr *meshkiterrors.Error
	if !errors.As(err, &meshkitErr) {
		return err
	}
	// One entry each: MeshKit joins entries with "." and no space.
	if advice.cause != "" {
		meshkitErr.ProbableCause = []string{advice.cause}
	}
	if advice.remedy != "" {
		meshkitErr.SuggestedRemediation = []string{advice.remedy}
	}
	return &serverError{err: err, cause: advice.cause, remedy: advice.remedy}
}

// truncate cuts text to at most limit bytes without splitting a character, and
// returns how much of limit is left.
func truncate(text string, limit int) (string, int) {
	if len(text) > limit {
		for limit > 0 && !utf8.RuneStart(text[limit]) {
			limit--
		}
		return text[:limit], 0
	}
	return text, limit - len(text)
}

// printable joins parts with spaces on one line, without control characters.
func printable(parts ...string) string {
	return strings.Join(strings.Fields(stripControl(strings.Join(parts, " "))), " ")
}

// stripControl drops control and format characters other than white space. A
// terminal escape sequence could otherwise rewrite what the terminal shows.
func stripControl(text string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\n', r == '\t':
			return r
		case r == '\r', r == '\v', r == '\f', r == '\u0085':
			return ' '
		case unicode.IsControl(r), unicode.Is(unicode.Cf, r):
			return -1
		}
		return r
	}, text)
}
