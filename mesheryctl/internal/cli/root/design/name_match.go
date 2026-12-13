package design

import (
	"fmt"
	"strings"

	"github.com/meshery/meshery/server/models"
)

// exactNameMatches keeps the designs whose name is exactly name. The server's
// search parameter is a substring match, so its results can include designs
// that only contain name. Case-sensitive matches win; otherwise fall back to
// case-insensitive ones.
func exactNameMatches(patterns []models.MesheryPattern, name string) []models.MesheryPattern {
	var exact, fold []models.MesheryPattern
	for _, p := range patterns {
		switch {
		case p.Name == name:
			exact = append(exact, p)
		case strings.EqualFold(p.Name, name):
			fold = append(fold, p)
		}
	}
	if len(exact) > 0 {
		return exact
	}
	return fold
}

// fetchAllPatternPages collects every page of a design name search. The server
// paginates the substring search (10 designs per page by default) and orders by
// updated_at, so a single request can omit the exact design when many stored
// names contain the search term. fetchPage is called with increasing page
// numbers starting at 0, and paging continues while pages are non-empty and
// fewer designs than totalCount have been gathered. A bounded page cap, derived
// from the first page's size, guarantees termination even if the server keeps
// returning the same non-empty page.
func fetchAllPatternPages(fetchPage func(page uint) (*models.PatternsAPIResponse, error)) ([]models.MesheryPattern, error) {
	var all []models.MesheryPattern
	positions := map[string]int{}
	// maxPages bounds the scan. It stays 0 until the first non-empty page sets
	// it from that page's size, so a server that keeps returning the same page
	// (never letting len(all) reach TotalCount) still terminates.
	var maxPages uint
	for page := uint(0); ; page++ {
		resp, err := fetchPage(page)
		if err != nil {
			return nil, err
		}
		if resp == nil || len(resp.Patterns) == 0 {
			break
		}
		// Offset paging shifts when a design is updated mid-lookup, so a page
		// can repeat a design already collected. Keep each design once; a
		// repeated ID replaces the stale earlier row.
		for _, p := range resp.Patterns {
			if p.ID != nil {
				key := fmt.Sprint(*p.ID)
				if pos, dup := positions[key]; dup {
					all[pos] = p
					continue
				}
				positions[key] = len(all)
			}
			all = append(all, p)
		}
		// A duplicate-only page must not stop the scan: a later page can still
		// hold the exact design, so keep paging until every counted design is
		// gathered.
		if uint(len(all)) >= resp.TotalCount {
			break
		}
		if maxPages == 0 {
			pageSize := uint(len(resp.Patterns))
			// Twice the pages a full scan needs leaves room for the duplicate
			// pages an offset shift can insert, while staying bounded.
			maxPages = 2 * ((resp.TotalCount + pageSize - 1) / pageSize)
		}
		if page+1 >= maxPages {
			break
		}
	}
	return all, nil
}
