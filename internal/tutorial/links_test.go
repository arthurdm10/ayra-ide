//go:build links

package tutorial

import (
	"context"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// linkAllowlist lists URLs known to block automated GET requests while opening
// normally in a browser, along with the reason.
var linkAllowlist = map[string]string{}

func TestLessonLinks(t *testing.T) {
	_, lessons, err := LoadEmbedded()
	require.NoError(t, err, "LoadEmbedded")
	client := &http.Client{Timeout: 20 * time.Second}
	check := func(lessonID, rawURL string) {
		if reason, ok := linkAllowlist[rawURL]; ok {
			t.Logf("allowlisted %s (%s): %s", lessonID, rawURL, reason)
			return
		}
		ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
		if err != nil {
			t.Errorf("%s: %s: build request: %v", lessonID, rawURL, err)
			return
		}
		req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; link-check)")
		resp, err := client.Do(req)
		if err == nil && (resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable) {
			// The site is busy, which says nothing about the page.
			_ = resp.Body.Close()
			time.Sleep(5 * time.Second)
			resp, err = client.Do(req)
		}
		if err != nil {
			t.Errorf("%s: %s: request failed: %v", lessonID, rawURL, err)
			return
		}
		_ = resp.Body.Close()
		assert.Less(t, resp.StatusCode, 400, "%s: %s: HTTP", lessonID, rawURL)
	}

	// Most of the links are on one site, web.archive.org, so few at a time.
	slots := make(chan struct{}, 4)
	seen := make(map[string]bool)
	var wg sync.WaitGroup
	for _, l := range lessons {
		for _, s := range l.Sources {
			for _, u := range []string{s.URL, s.Archived} {
				if u == "" || seen[u] {
					continue
				}
				seen[u] = true
				slots <- struct{}{}
				wg.Go(func() {
					defer func() { <-slots }()
					check(l.ID, u)
				})
			}
		}
	}
	wg.Wait()
	t.Logf("checked %d links", len(seen))
}
