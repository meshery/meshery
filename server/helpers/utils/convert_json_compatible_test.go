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

func TestConvertToJSONCompatibleStringKeyCollision(t *testing.T) {
	got := ConvertToJSONCompatible(map[interface{}]interface{}{
		"1": "string",
		1:   "int",
	})
	want := map[string]interface{}{"1": "string"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ConvertToJSONCompatible() = %#v, want %#v", got, want)
	}
}

func TestConvertToJSONCompatibleNestedStringKeyedMapAndSlice(t *testing.T) {
	got := ConvertToJSONCompatible(map[string]interface{}{
		"nested": map[interface{}]interface{}{2: "value"},
		"list":   []interface{}{map[interface{}]interface{}{3: "item"}},
	})
	want := map[string]interface{}{
		"nested": map[string]interface{}{"2": "value"},
		"list":   []interface{}{map[string]interface{}{"3": "item"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ConvertToJSONCompatible() = %#v, want %#v", got, want)
	}
}
