//go:build links

package tutorial

import (
	"context"
	"net/http"
	"testing"
	"time"
)

// linkAllowlist lists URLs known to block automated GET requests while opening
// normally in a browser, along with the reason.
var linkAllowlist = map[string]string{}

func TestLessonLinks(t *testing.T) {
	_, lessons, err := LoadEmbedded()
	if err != nil {
		t.Fatalf("LoadEmbedded: %v", err)
	}
	client := &http.Client{Timeout: 20 * time.Second}
	seen := make(map[string]bool)

	check := func(lessonID, rawURL string) {
		if rawURL == "" || seen[rawURL] {
			return
		}
		seen[rawURL] = true
		if reason, ok := linkAllowlist[rawURL]; ok {
			t.Logf("allowlisted %s (%s): %s", lessonID, rawURL, reason)
			return
		}
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
		if err != nil {
			t.Errorf("%s: %s: build request: %v", lessonID, rawURL, err)
			return
		}
		req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; link-check)")
		resp, err := client.Do(req)
		if err != nil {
			t.Errorf("%s: %s: request failed: %v", lessonID, rawURL, err)
			return
		}
		_ = resp.Body.Close()
		if resp.StatusCode >= 400 {
			t.Errorf("%s: %s: HTTP %d", lessonID, rawURL, resp.StatusCode)
		}
	}

	for _, l := range lessons {
		for _, s := range l.Sources {
			check(l.ID, s.URL)
			check(l.ID, s.Archived)
		}
	}
}
