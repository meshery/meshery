package httputil

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

// TestProviderMetadataIsNotAddedTwice pins that tagging an error that already
// carries a status or a Retry-After keeps the first one and leaves the error
// text alone, so wrapping an error that holds the status, such as ErrFetch,
// with the response's metadata only adds a 429's delay.
func TestProviderMetadataIsNotAddedTwice(t *testing.T) {
	base := WithProviderStatus(fmt.Errorf("fetch failed"), http.StatusTooManyRequests)

	for _, status := range []int{http.StatusTooManyRequests, http.StatusBadGateway} {
		again := WithProviderStatus(base, status)
		if again.Error() != base.Error() {
			t.Errorf("tagging %d again changed the error:\n%q\nwant\n%q", status, again.Error(), base.Error())
		}
		if got, _ := ProviderStatusCode(again); got != http.StatusTooManyRequests {
			t.Errorf("status = %d, want the first status 429", got)
		}
	}

	delayed := WithProviderRetryAfter(base, "7")
	again := WithProviderRetryAfter(delayed, "30")
	if again.Error() != delayed.Error() {
		t.Errorf("tagging a delay again changed the error:\n%q\nwant\n%q", again.Error(), delayed.Error())
	}
	if got, _ := ProviderRetryAfterSeconds(again); got != "7" {
		t.Errorf("retry after = %q, want the first delay 7", got)
	}
}

// TestPreserveProviderResponseMetadataTwiceAddsNothing pins that applying the
// metadata a second time, as a caller that wraps ErrUnreachableRemoteProvider
// does now that it keeps the metadata itself, adds no second status or delay,
// and that metadata the replacement already carries wins over the source's.
func TestPreserveProviderResponseMetadataTwiceAddsNothing(t *testing.T) {
	source := WithProviderRetryAfter(WithProviderStatus(fmt.Errorf("refresh failed"), http.StatusTooManyRequests), "29")

	once := PreserveProviderResponseMetadata(fmt.Errorf("replacement"), source)
	twice := PreserveProviderResponseMetadata(once, source)
	if twice.Error() != once.Error() {
		t.Errorf("second application changed the error:\n%q\nwant\n%q", twice.Error(), once.Error())
	}
	if n := strings.Count(twice.Error(), "remote provider responded with HTTP"); n != 1 {
		t.Errorf("status line appears %d times, want 1: %q", n, twice.Error())
	}
	if got, _ := ProviderStatusCode(twice); got != http.StatusTooManyRequests {
		t.Errorf("status = %d, want 429", got)
	}
	if got, _ := ProviderRetryAfterSeconds(twice); got != "29" {
		t.Errorf("retry after = %q, want 29", got)
	}

	own := WithProviderStatus(fmt.Errorf("replacement"), http.StatusForbidden)
	kept := PreserveProviderResponseMetadata(own, source)
	if got, _ := ProviderStatusCode(kept); got != http.StatusForbidden {
		t.Errorf("status = %d, want the replacement's own 403", got)
	}
	if got, _ := ProviderRetryAfterSeconds(kept); got != "29" {
		t.Errorf("retry after = %q, want the source's 29, since the replacement had none", got)
	}
}
