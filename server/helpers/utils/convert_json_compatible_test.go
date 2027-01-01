// SPDX-FileCopyrightText: The Meshery Authors
// SPDX-License-Identifier: Apache-2.0

package utils

import (
	"reflect"
	"testing"
)

func TestConvertToJSONCompatibleNonStringKeys(t *testing.T) {
	got := ConvertToJSONCompatible(map[interface{}]interface{}{
		1:    "value",
		true: map[interface{}]interface{}{2: "nested"},
	})
	want := map[string]interface{}{
		"1":    "value",
		"true": map[string]interface{}{"2": "nested"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ConvertToJSONCompatible() = %#v, want %#v", got, want)
	}
}
