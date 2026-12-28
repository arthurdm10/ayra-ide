package ai

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// httpEndpoint serves h and returns an endpoint pointing at it.
func httpEndpoint(t *testing.T, h http.HandlerFunc) Endpoint {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return Endpoint{BaseURL: srv.URL + "/v1", Model: "m", APIKey: "k"}
}

// httpReply answers every request with a fixed status and body.
func httpReply(status int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}
}

func httpContent(content string) http.HandlerFunc {
	return httpReply(http.StatusOK, `{"choices":[{"message":{"content":`+strconv.Quote(content)+`}}]}`)
}

func TestCompleteSendsChatRequest(t *testing.T) {
	for _, tc := range []struct{ key, slash, auth string }{
		{"k", "", "Bearer k"},
		{"", "", ""},
		{"k", "/", "Bearer k"},
	} {
		ep := httpEndpoint(t, func(w http.ResponseWriter, r *http.Request) {
			assert.Equal(t, http.MethodPost, r.Method)
			assert.Equal(t, "/v1/chat/completions", r.URL.Path)
			assert.Equal(t, "application/json", r.Header.Get("Content-Type"))
			assert.Equal(t, tc.auth, r.Header.Get("Authorization"))
			body, err := io.ReadAll(r.Body)
			assert.NoError(t, err)
			assert.JSONEq(t, `{"model":"m","stream":false,"messages":[
				{"role":"system","content":"S"},{"role":"user","content":"U"}]}`, string(body))
			httpContent("hi")(w, r)
		})
		ep.APIKey = tc.key
		ep.BaseURL += tc.slash

		got, err := Complete(t.Context(), ep, "S", "U")
		require.NoError(t, err)
		assert.Equal(t, "hi", got)
	}
}

func TestCompleteErrors(t *testing.T) {
	for name, tc := range map[string]struct {
		status int
		body   string
		want   []string
		is     error
	}{
		"error object": {404, `{"error":{"message":"model 'x' not found"}}`, []string{"404", "model 'x' not found"}, nil},
		"error string": {500, `{"error":"boom"}`, []string{"500", "boom"}, nil},
		"plain body":   {502, "bad gateway", []string{"502", "bad gateway"}, nil},
		"long body":    {502, strings.Repeat("a", 200) + "TAIL", []string{"502", strings.Repeat("a", 200)}, nil},
		"no choices":   {200, `{"choices":[]}`, nil, ErrNoAnswer},
		"blank":        {200, `{"choices":[{"message":{"content":"  "}}]}`, nil, ErrNoAnswer},
		"not json":     {200, "not json", nil, nil},
		"too large":    {200, `{"choices":[{"message":{"content":"` + strings.Repeat("a", 2<<20) + `"}}]}`, []string{"1 MiB"}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Complete(t.Context(), httpEndpoint(t, httpReply(tc.status, tc.body)), "S", "U")
			require.Error(t, err)
			msg := err.Error()
			for _, want := range tc.want {
				assert.Contains(t, msg, want)
			}
			if tc.is != nil {
				assert.ErrorIs(t, err, tc.is)
			}
			assert.NotContains(t, msg, "k")
			assert.NotContains(t, msg, "TAIL")
		})
	}

	t.Run("cancelled", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		ep := httpEndpoint(t, func(_ http.ResponseWriter, r *http.Request) {
			_, _ = io.Copy(io.Discard, r.Body)
			cancel()
			<-r.Context().Done()
		})
		_, err := Complete(ctx, ep, "S", "U")
		require.ErrorIs(t, err, context.Canceled)
		assert.NotContains(t, err.Error(), "k")
	})
}

// A server may quote the credential back; it must not reach the dialog.
func TestCompleteRedactsAPIKey(t *testing.T) {
	const key = "sk-secret"
	for _, h := range []http.HandlerFunc{
		httpReply(401, `{"error":{"message":"bad key sk-secret"}}`),
		httpReply(401, strings.Repeat("a", 195)+key),
		func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "http://sk-secret.invalid/", http.StatusTemporaryRedirect)
		},
	} {
		ep := httpEndpoint(t, h)
		ep.APIKey = key
		_, err := Complete(t.Context(), ep, "S", "U")
		require.Error(t, err)
		assert.NotContains(t, err.Error(), "sk-se")
	}
}

func TestCompleteRefusesRedirect(t *testing.T) {
	var seen atomic.Int32
	other := httpEndpoint(t, func(http.ResponseWriter, *http.Request) { seen.Add(1) })
	ep := httpEndpoint(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.BaseURL, http.StatusTemporaryRedirect)
	})

	_, err := Complete(t.Context(), ep, "S", "U")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "redirect")
	assert.Contains(t, err.Error(), other.Host())
	assert.Zero(t, seen.Load())
}

func TestCompleteStripsThinkBlock(t *testing.T) {
	for content, want := range map[string]string{
		"<think>plan\nmore</think>\n\nAnswer": "Answer",
		"Answer with <think> inside":          "Answer with <think> inside",
	} {
		got, err := Complete(t.Context(), httpEndpoint(t, httpContent(content)), "S", "U")
		require.NoError(t, err)
		assert.Equal(t, want, got)
	}
}
