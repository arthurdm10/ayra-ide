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
			assert.JSONEq(t, `{"model":"m","stream":true,"messages":[
				{"role":"system","content":"S"},{"role":"user","content":"U"}]}`, string(body))
			httpContent("hi")(w, r)
		})
		ep.APIKey = tc.key
		ep.BaseURL += tc.slash

		got, err := Complete(t.Context(), ep, "S", "U", nil, nil)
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
			_, err := Complete(t.Context(), httpEndpoint(t, httpReply(tc.status, tc.body)), "S", "U", nil, nil)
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
		_, err := Complete(ctx, ep, "S", "U", nil, nil)
		require.ErrorIs(t, err, context.Canceled)
		assert.NotContains(t, err.Error(), "k")
	})
}

// A server that cannot stream may refuse the request instead of ignoring "stream".
func TestCompleteRetriesWithoutStream(t *testing.T) {
	for name, tc := range map[string]struct {
		status   int
		always   bool // also refuses the request without "stream"
		requests int32
	}{
		"400":            {400, false, 2},
		"422":            {422, false, 2},
		"501":            {501, false, 2},
		"other status":   {500, false, 1},
		"refuses anyway": {400, true, 2},
	} {
		t.Run(name, func(t *testing.T) {
			var seen atomic.Int32
			ep := httpEndpoint(t, func(w http.ResponseWriter, r *http.Request) {
				seen.Add(1)
				body, err := io.ReadAll(r.Body)
				assert.NoError(t, err)
				if tc.always || strings.Contains(string(body), `"stream":true`) {
					httpReply(tc.status, `{"error":"no streaming"}`)(w, r)
					return
				}
				httpContent("hi")(w, r)
			})
			resent := int32(0)
			got, err := Complete(t.Context(), ep, "S", "U", nil, func() { resent++ })
			assert.Equal(t, tc.requests, seen.Load())
			assert.Equal(t, tc.requests-1, resent, "the caller hears of each second request")
			if tc.requests == 2 && !tc.always {
				require.NoError(t, err)
				assert.Equal(t, "hi", got)
				return
			}
			assert.ErrorContains(t, err, "no streaming")
		})
	}
}

func TestCompletePlainReplyShapes(t *testing.T) {
	parts := `{"choices":[{"message":{"content":[{"type":"thinking","thinking":[]},{"type":"text","text":"hi"}]},"finish_reason":"stop"}]}`
	got, err := Complete(t.Context(), httpEndpoint(t, httpReply(200, parts)), "S", "U", nil, nil)
	require.NoError(t, err)
	assert.Equal(t, "hi", got)

	cut := `{"choices":[{"message":{"content":"half"},"finish_reason":"length"}]}`
	got, err = Complete(t.Context(), httpEndpoint(t, httpReply(200, cut)), "S", "U", nil, nil)
	require.ErrorContains(t, err, "length limit")
	assert.Equal(t, "half", got)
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
		_, err := Complete(t.Context(), ep, "S", "U", nil, nil)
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

	_, err := Complete(t.Context(), ep, "S", "U", nil, nil)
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
		got, err := Complete(t.Context(), httpEndpoint(t, httpContent(content)), "S", "U", nil, nil)
		require.NoError(t, err)
		assert.Equal(t, want, got)
	}
}

// Some servers write "/" as "\/", so the key only shows up once decoded.
func TestCompleteRedactsDecodedAndStatusLineKey(t *testing.T) {
	const key = "ab/cd"
	for name, h := range map[string]http.HandlerFunc{
		"escaped message":    httpReply(401, `{"error":{"message":"bad key ab\/cd"}}`),
		"escaped other body": httpReply(401, `{"detail":"bad key ab\/cd"}`),
		"cut at the cap":     httpReply(401, `{"error":"`+strings.Repeat("a", 497)+`ab\/cd"}`),
		"decode error":       httpReply(200, `{"ab/cd":1,"ab/cd":2}`),
		"status line": func(w http.ResponseWriter, _ *http.Request) {
			conn, _, err := http.NewResponseController(w).Hijack()
			if !assert.NoError(t, err) {
				return
			}
			defer func() { _ = conn.Close() }()
			_, _ = io.WriteString(conn, "HTTP/1.1 401 bad key ab/cd\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
		},
	} {
		t.Run(name, func(t *testing.T) {
			ep := httpEndpoint(t, h)
			ep.APIKey = key
			_, err := Complete(t.Context(), ep, "S", "U", nil, nil)
			require.Error(t, err)
			msg := err.Error()
			assert.NotContains(t, msg, key)
			assert.NotContains(t, msg, `ab\/cd`)
			assert.NotContains(t, msg, "aab")
		})
	}
}

func TestCompleteRedactionKeepsContextErrors(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	// The key is part of the URL, which the transport error quotes.
	_, err := Complete(ctx, Endpoint{BaseURL: "http://127.0.0.1:1/sk-secret", APIKey: "sk-secret"}, "S", "U", nil, nil)
	require.ErrorIs(t, err, context.Canceled)
	assert.NotContains(t, err.Error(), "sk-secret")
}

func TestCompleteCleansServerMessage(t *testing.T) {
	// 499 bytes, then a two-byte rune straddling the 500-byte cap.
	long := strings.Repeat("a", 495) + "\\u001b\\n\\t.é" + "TAIL"
	_, err := Complete(t.Context(), httpEndpoint(t, httpReply(500, `{"error":"`+long+`"}`)), "S", "U", nil, nil)
	require.Error(t, err)
	assert.Equal(t, "500 Internal Server Error: "+strings.Repeat("a", 495)+"   .", err.Error())
}

func TestCompleteKeepsStatusOnReadError(t *testing.T) {
	ep := httpEndpoint(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", "100")
		w.WriteHeader(http.StatusBadGateway)
		_, _ = io.WriteString(w, "cut")
	})
	_, err := Complete(t.Context(), ep, "S", "U", nil, nil)
	require.ErrorIs(t, err, io.ErrUnexpectedEOF)
	assert.Contains(t, err.Error(), "502")
}

// The preview names one destination: plain http must not detour through a proxy.
func TestHTTPClientProxy(t *testing.T) {
	t.Setenv("HTTP_PROXY", "http://proxy.invalid:3128")
	t.Setenv("HTTPS_PROXY", "http://proxy.invalid:3128")
	t.Setenv("NO_PROXY", "")
	transport, ok := httpClient.Transport.(*http.Transport)
	require.True(t, ok)
	for scheme, want := range map[string]string{"http": "", "https": "proxy.invalid:3128"} {
		req, err := http.NewRequest(http.MethodPost, scheme+"://api.example.com/v1", nil)
		require.NoError(t, err)
		proxy, err := transport.Proxy(req)
		require.NoError(t, err)
		host := ""
		if proxy != nil {
			host = proxy.Host
		}
		assert.Equal(t, want, host, scheme)
	}
}
