package updater

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

// Tests that CheckLatestFromURL queries a geodata release API endpoint and parses the release metadata.
func TestCheckLatestGeodata(t *testing.T) {
	t.Parallel()
	const mockTag = "202611062204"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"tag_name": "%s", "name": "Released on %s"}`, mockTag, mockTag)
	}))
	defer srv.Close()

	rel, err := CheckLatestFromURL(context.Background(), srv.URL, HTTPClientOptions{})
	if err != nil {
		t.Fatalf("CheckLatestFromURL failed: %v", err)
	}
	if rel == nil || rel.TagName != mockTag {
		t.Fatalf("expected release tag %q, got %+v", mockTag, rel)
	}
}
