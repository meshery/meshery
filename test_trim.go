package main

import (
    "fmt"
    "strings"
)

func trimFilterValues(values []string) []string {
	trimmed := make([]string, 0, len(values))
	for _, value := range values {
		for _, part := range strings.Split(value, ",") {
			if part = strings.TrimSpace(part); part != "" {
				trimmed = append(trimmed, part)
			}
		}
	}
	return trimmed
}

func main() {
    fmt.Println("Test 1: trim whitespace")
    result := trimFilterValues([]string{" kubernetes "})
    expected := []string{"kubernetes"}
    if len(result) == len(expected) && result[0] == expected[0] {
        fmt.Println("  PASS")
    } else {
        fmt.Printf("  FAIL: got %v, want %v\n", result, expected)
    }

    fmt.Println("Test 2: remove blank values")
    result = trimFilterValues([]string{"  "})
    expected = []string{}
    if len(result) == len(expected) {
        fmt.Println("  PASS")
    } else {
        fmt.Printf("  FAIL: got %v, want %v\n", result, expected)
    }

    fmt.Println("Test 3: comma-separated with spaces")
    result = trimFilterValues([]string{"kubernetes, prometheus"})
    expected = []string{"kubernetes", "prometheus"}
    if len(result) == 2 && result[0] == "kubernetes" && result[1] == "prometheus" {
        fmt.Println("  PASS")
    } else {
        fmt.Printf("  FAIL: got %v, want %v\n", result, expected)
    }

    fmt.Println("Test 4: multiple values in slice")
    result = trimFilterValues([]string{" a ", "b, c"})
    expected = []string{"a", "b", "c"}
    if len(result) == 3 && result[0] == "a" && result[1] == "b" && result[2] == "c" {
        fmt.Println("  PASS")
    } else {
        fmt.Printf("  FAIL: got %v, want %v\n", result, expected)
    }

    fmt.Println("Test 5: comma-separated with blank parts")
    result = trimFilterValues([]string{"kubernetes, , prometheus"})
    expected = []string{"kubernetes", "prometheus"}
    if len(result) == 2 && result[0] == "kubernetes" && result[1] == "prometheus" {
        fmt.Println("  PASS")
    } else {
        fmt.Printf("  FAIL: got %v, want %v\n", result, expected)
    }
}
