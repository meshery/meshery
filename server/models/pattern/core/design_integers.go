package core

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"

	"github.com/meshery/meshkit/encoding"
	pattern "github.com/meshery/schemas/models/v1beta3/design"
)

// UnmarshalDesign decodes a JSON or YAML design file and keeps every integer in
// a component's configuration exact. Use it instead of encoding.Unmarshal
// wherever the decoded design is written out again.
func UnmarshalDesign(data []byte, design *pattern.PatternFile) error {
	if err := encoding.Unmarshal(data, design); err != nil {
		return err
	}
	if !json.Valid(data) {
		// yaml.v3 decodes integers as integers.
		return nil
	}
	return RestoreConfigurationIntegers(data, design)
}

// RestoreConfigurationIntegers replaces the component configurations of a
// design that encoding/json decoded from data with ones that hold integers as
// int64 or uint64. encoding/json stores every number of an untyped map as
// float64, which rounds integers above 2^53. Only component configurations are
// restored; integers elsewhere in the design, such as metadata, still round.
//
// A whole number written with a fraction or an exponent (9007199254740993.0,
// 9.007199254740993e15) is restored too. A number that is not whole, or does
// not fit 64 bits, stays a float64: yaml.v3 writes the types that could hold
// it, json.Number and big.Int, as quoted strings.
//
// Both decodes read the same document, so the components pair by index. For a
// .json file the design and data are the same bytes, since SanitizeFile does not
// rewrite them.
func RestoreConfigurationIntegers(data []byte, design *pattern.PatternFile) error {
	var exact struct {
		Components []*struct {
			Configuration map[string]interface{} `json:"configuration"`
		} `json:"components"`
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if err := dec.Decode(&exact); err != nil {
		return err
	}
	for i, comp := range exact.Components {
		if comp == nil || i >= len(design.Components) || design.Components[i] == nil {
			continue
		}
		for key, value := range comp.Configuration {
			typed, err := typedNumbers(value)
			if err != nil {
				return err
			}
			comp.Configuration[key] = typed
		}
		design.Components[i].Configuration = comp.Configuration
	}
	return nil
}

// typedNumbers replaces each json.Number in value, at any depth, with the Go
// number that holds it.
func typedNumbers(value interface{}) (interface{}, error) {
	switch v := value.(type) {
	case json.Number:
		if i, err := strconv.ParseInt(v.String(), 10, 64); err == nil {
			return i, nil
		}
		if u, err := strconv.ParseUint(v.String(), 10, 64); err == nil {
			return u, nil
		}
		if whole, ok := wholeNumber(v.String()); ok {
			return whole, nil
		}
		return v.Float64()
	case map[string]interface{}:
		for key, nested := range v {
			typed, err := typedNumbers(nested)
			if err != nil {
				return nil, err
			}
			v[key] = typed
		}
	case []interface{}:
		for i, nested := range v {
			typed, err := typedNumbers(nested)
			if err != nil {
				return nil, err
			}
			v[i] = typed
		}
	}
	return value, nil
}

// wholeNumber returns the int64 or uint64 that a number written with a fraction
// or an exponent holds, when its value is whole and fits. It works on the digits
// in one linear pass and never builds a number of arbitrary size: a value with
// more than 20 integer digits cannot fit 64 bits, so it is rejected before any
// digit is expanded.
func wholeNumber(literal string) (interface{}, bool) {
	s := literal
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")

	exp := 0
	if i := strings.IndexAny(s, "eE"); i >= 0 {
		e, err := strconv.Atoi(s[i+1:])
		if err != nil {
			return nil, false
		}
		exp = e
		s = s[:i]
	}
	intPart, fracPart, _ := strings.Cut(s, ".")

	digits := intPart + fracPart
	point := len(intPart) + exp
	// A leading zero does not change the value, but it moves the point left.
	trimmed := strings.TrimLeft(digits, "0")
	point -= len(digits) - len(trimmed)
	digits = trimmed
	if digits == "" {
		return int64(0), true
	}
	if point < 0 || point > 20 {
		return nil, false
	}
	if len(digits) > point {
		if strings.Trim(digits[point:], "0") != "" {
			return nil, false
		}
		digits = digits[:point]
	} else {
		digits += strings.Repeat("0", point-len(digits))
	}

	if neg {
		if i, err := strconv.ParseInt("-"+digits, 10, 64); err == nil {
			return i, true
		}
		return nil, false
	}
	if i, err := strconv.ParseInt(digits, 10, 64); err == nil {
		return i, true
	}
	if u, err := strconv.ParseUint(digits, 10, 64); err == nil {
		return u, true
	}
	return nil, false
}
