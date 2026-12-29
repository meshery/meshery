package main

import (
    "fmt"
    "net/url"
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
    // Simulating test: "filters are trimmed and blank ones are left out"
    fmt.Println("Test 1: filters are trimmed and blank ones are left out")
    kind := trimFilterValues([]string{" kubernetes "})
    status := trimFilterValues([]string{"  "})
    
    querySearch := url.Values{}
    for _, k := range kind {
        querySearch.Add("kind", k)
    }
    for _, s := range status {
        querySearch.Add("status", s)
    }
    querySearch.Set("page", "0")
    querySearch.Set("pagesize", "10")
    
    url1 := "/api/integrations/connections?" + querySearch.Encode()
    expected1 := "/api/integrations/connections?kind=kubernetes&page=0&pagesize=10"
    
    if url1 == expected1 {
        fmt.Println("  PASS")
    } else {
        fmt.Printf("  FAIL\n    Got:      %s\n    Expected: %s\n", url1, expected1)
    }
    
    // Simulating test: "comma-separated filters are trimmed one by one"
    fmt.Println("Test 2: comma-separated filters are trimmed one by one")
    kind = trimFilterValues([]string{"kubernetes, prometheus"})
    status = trimFilterValues([]string{})
    
    querySearch = url.Values{}
    for _, k := range kind {
        querySearch.Add("kind", k)
    }
    for _, s := range status {
        querySearch.Add("status", s)
    }
    querySearch.Set("page", "0")
    querySearch.Set("pagesize", "10")
    
    url2 := "/api/integrations/connections?" + querySearch.Encode()
    expected2 := "/api/integrations/connections?kind=kubernetes&kind=prometheus&page=0&pagesize=10"
    
    if url2 == expected2 {
        fmt.Println("  PASS")
    } else {
        fmt.Printf("  FAIL\n    Got:      %s\n    Expected: %s\n", url2, expected2)
    }
    
    // Verifying the --search flag behavior (should be trimmed but not split)
    fmt.Println("Test 3: --search flag trimming (from test at line 167)")
    querySearch = url.Values{}
    search := strings.TrimSpace(" prod ")
    if search != "" {
        querySearch.Set("search", search)
    }
    querySearch.Set("page", "0")
    querySearch.Set("pagesize", "10")
    
    url3 := "/api/integrations/connections?" + querySearch.Encode()
    expected3 := "/api/integrations/connections?page=0&pagesize=10&search=prod"
    
    // URL.Values doesn't guarantee order, so compare as sets
    if strings.Contains(url3, "search=prod") && strings.Contains(url3, "page=0") && strings.Contains(url3, "pagesize=10") {
        fmt.Println("  PASS")
    } else {
        fmt.Printf("  FAIL\n    Got:      %s\n    Expected: %s\n", url3, expected3)
    }
}
