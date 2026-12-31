package ai

import (
	"context"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func httpDelta(content string) string {
	return `data: {"choices":[{"delta":{"content":` + strconv.Quote(content) + `},"finish_reason":null}]}` + "\n\n"
}

// httpEvents answers with body as a stream of server-sent events.
func httpEvents(body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
		_, _ = io.WriteString(w, body)
	}
}

// httpCut sends body, then breaks the connection in the middle of the reply.
func httpCut(body string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		httpEvents(body)(w, r)
		_ = http.NewResponseController(w).Flush()
		panic(http.ErrAbortHandler)
	}
}

const httpDone = "data: [DONE]\n\n"

// httpFinish is the chunk that says why the model stopped.
func httpFinish(reason string) string {
	return `data: {"choices":[{"delta":{},"finish_reason":"` + reason + `"}]}` + "\n\n"
}

func TestCompleteStream(t *testing.T) {
	stop := httpFinish("stop")
	for name, tc := range map[string]struct {
		body string
		want string
		seen []string
	}{
		"deltas":          {httpDelta("Hel") + httpDelta("lo") + httpDone, "Hello", []string{"Hel", "Hello"}},
		"no space":        {`data:{"choices":[{"delta":{"content":"a"}}]}` + "\n\ndata:[DONE]", "a", []string{"a"}},
		"comments, blank": {": ping\n\n\nevent: x\nid: 1\ndata:\n" + httpDelta("a") + httpDone, "a", []string{"a"}},
		"CRLF":            {strings.ReplaceAll(httpDelta("a")+httpDone, "\n", "\r\n"), "a", []string{"a"}},
		"no content": {`data: {"error":null,"choices":[]}` + "\ndata: {\"usage\":{}}\n" +
			`data: {"choices":[{"delta":{"role":"assistant","content":null}}]}` + "\n" + httpDelta("a") + httpDone, "a", []string{"a"}},
		"finish without DONE": {httpDelta("a") + stop, "a", []string{"a"}},
		"after DONE":          {httpDelta("a") + httpDone + httpDelta("b"), "a", []string{"a"}},
		"think split": {httpDelta("\n<th") + httpDelta("ink>secret") + httpDelta("</thi") + httpDelta("nk>\n\n") +
			httpDelta("Answer") + httpDone, "Answer", []string{"Answer"}},
		"BOM":               {"\ufeff" + httpDelta("a") + httpDone, "a", []string{"a"}},
		"CR only":           {strings.ReplaceAll(httpDelta("a")+httpDone, "\n", "\r"), "a", []string{"a"}},
		"junk after finish": {httpDelta("a") + stop + "data: oops\n", "a", []string{"a"}},
		"parts": {`data: {"choices":[{"delta":{"content":[{"type":"thinking","thinking":[{"type":"text","text":"secret"}]},` +
			`{"type":"text","text":"a"},{"type":"text","text":"b"}]}}]}` + "\n\n" + httpDone, "ab", []string{"ab"}},
		"framing over 1 MiB": {strings.Repeat(": "+strings.Repeat("x", 1000)+"\n", 1100) + httpDelta("a") + httpDone, "a", []string{"a"}},
	} {
		t.Run(name, func(t *testing.T) {
			var seen []string
			got, err := Complete(t.Context(), httpEndpoint(t, httpEvents(tc.body)), "S", "U", func(s string) { seen = append(seen, s) }, nil)
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
			assert.Equal(t, tc.seen, seen)
		})
	}
}

// A proxy may drop or change the Content-Type of a stream.
func TestCompleteStreamUnderAnotherContentType(t *testing.T) {
	for _, kind := range []string{"application/json", ""} {
		for _, start := range []string{"", "\ufeff", ": ping\n", "event: x\n"} {
			ep := httpEndpoint(t, func(w http.ResponseWriter, _ *http.Request) {
				if kind != "" {
					w.Header().Set("Content-Type", kind)
				}
				_, _ = io.WriteString(w, start+httpDelta("Hel")+httpDelta("lo")+httpDone)
			})
			var seen []string
			got, err := Complete(t.Context(), ep, "S", "U", func(s string) { seen = append(seen, s) }, nil)
			require.NoError(t, err, "%q after %q", kind, start)
			assert.Equal(t, "Hello", got)
			assert.Equal(t, []string{"Hel", "Hello"}, seen)
		}
	}
}

func TestCompleteStreamFailures(t *testing.T) {
	long := strings.Repeat("a", 600<<10)
	for name, tc := range map[string]struct {
		handler http.HandlerFunc
		partial string
		want    string
		is      error
	}{
		"ended early":       {httpEvents(httpDelta("half")), "half", "ended early", io.ErrUnexpectedEOF},
		"cut off":           {httpCut(httpDelta("half")), "half", "read the reply", io.ErrUnexpectedEOF},
		"cut in a line":     {httpCut(httpDelta("half") + `data: {"choi`), "half", "read the reply", io.ErrUnexpectedEOF},
		"ended in a line":   {httpEvents(httpDelta("half") + `data: {"choi`), "half", "ended early", io.ErrUnexpectedEOF},
		"bad chunk":         {httpEvents(httpDelta("half") + "data: {\n" + httpDone), "half", "decode the reply", nil},
		"error object":      {httpEvents(httpDelta("half") + `data: {"error":{"message":"overloaded, key sk-secret"}}` + "\n"), "half", "overloaded, key [API key]", nil},
		"error string":      {httpEvents(`data: {"error":"bad sk-secret"}` + "\n"), "", "bad [API key]", nil},
		"text too large":    {httpEvents(httpDelta(long) + httpDelta(long) + httpDone), long, "1 MiB", nil},
		"line too large":    {httpEvents(httpDelta("half") + httpDelta(long+long)), "half", "1 MiB", nil},
		"nothing":           {httpEvents(httpDone), "", ErrNoAnswer.Error(), ErrNoAnswer},
		"only thinking":     {httpEvents(httpDelta("<think>secret") + httpDone), "", ErrNoAnswer.Error(), ErrNoAnswer},
		"cut in a thinking": {httpEvents(httpDelta("<think>secret")), "", "ended early", nil},
		"length":            {httpEvents(httpDelta("half") + httpFinish("length") + httpDone), "half", "length limit", nil},
		"content filter":    {httpEvents(httpDelta("half") + httpFinish("content_filter")), "half", "content filter", nil},
		"error event":       {httpEvents(httpDelta("half") + "event: error\ndata: {\"message\":\"boom sk-secret\"}\n\n"), "half", "boom [API key]", nil},
		"error line":        {httpEvents(httpDelta("half") + "error: {\"message\":\"boom sk-secret\"}\n\n"), "half", "boom [API key]", nil},
	} {
		t.Run(name, func(t *testing.T) {
			ep := httpEndpoint(t, tc.handler)
			ep.APIKey = "sk-secret"
			got, err := Complete(t.Context(), ep, "S", "U", nil, nil)
			require.ErrorContains(t, err, tc.want)
			assert.True(t, got == tc.partial, "got %d bytes, want %d", len(got), len(tc.partial))
			assert.NotContains(t, err.Error(), "sk-secret")
			if tc.is != nil {
				assert.ErrorIs(t, err, tc.is)
			}
		})
	}
}

func TestCompleteStreamTimeout(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	ep := httpEndpoint(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		httpEvents(httpDelta("half"))(w, r)
		_ = http.NewResponseController(w).Flush()
		<-r.Context().Done()
	})
	got, err := Complete(ctx, ep, "S", "U", func(string) { cancel() }, nil)
	require.ErrorIs(t, err, context.Canceled)
	assert.Equal(t, "half", got)
}

// A server may keep the connection open after the model's last chunk.
func TestCompleteStreamEndsAtFinishReason(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	ep := httpEndpoint(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		httpEvents(httpDelta("a")+httpFinish("stop"))(w, r)
		_ = http.NewResponseController(w).Flush()
		<-r.Context().Done()
	})
	got, err := Complete(ctx, ep, "S", "U", nil, nil)
	require.NoError(t, err)
	require.NoError(t, ctx.Err(), "it waited for the server to close")
	assert.Equal(t, "a", got)
}

// A server that ignores "stream" gets the same treatment of its thinking.
func TestCompleteHidesOpenThinkBlockOfPlainReply(t *testing.T) {
	_, err := Complete(t.Context(), httpEndpoint(t, httpContent("<think>secret")), "S", "U", nil, nil)
	assert.ErrorIs(t, err, ErrNoAnswer)
}
