package ai

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"
)

// ErrNoAnswer reports a successful reply that carries no text to show.
var ErrNoAnswer = errors.New("the model returned no text")

// httpReplyLimit bounds the memory a misbehaving server can make the IDE use.
const httpReplyLimit = 1 << 20

var errHTTPTooLarge = errors.New("the reply is larger than 1 MiB")

// httpClient refuses redirects: a 307 would resend the prompt to a host the
// preview never named. Deadlines come from the request context.
var httpClient = &http.Client{
	Transport: httpTransport(),
	CheckRedirect: func(req *http.Request, _ []*http.Request) error {
		return fmt.Errorf("refused redirect to %s", req.URL.Host)
	},
}

// httpTransport is the default transport without a proxy for plain http, where
// the proxy would read the prompt and the key: the preview promises one
// destination. An https proxy only tunnels, so the environment's still applies.
func httpTransport() *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.Proxy = func(req *http.Request) (*url.URL, error) {
		if req.URL.Scheme == "http" {
			return nil, nil
		}
		return http.ProxyFromEnvironment(req)
	}
	return t
}

type httpMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// Complete sends one system and one user message and returns the reply text,
// without a leading <think> block. It makes exactly one request.
//
// It asks for a stream of server-sent events and also takes a plain JSON reply.
// For a stream, onText, when not nil, gets all the text so far each time it
// grows, on this goroutine; nothing of a <think> block is passed on. A stream
// that fails returns the text received so far together with the error.
//
// A reply with no text is ErrNoAnswer, and context errors stay matchable with
// errors.Is. Redirects, non-2xx statuses and replies over 1 MiB fail; of a
// stream, the text and each line are limited, not the framing around them.
// ep.APIKey never appears in the error text.
func Complete(ctx context.Context, ep Endpoint, system, user string, onText func(string)) (string, error) {
	text, err := httpChat(ctx, ep, system, user, onText)
	if err != nil {
		return text, httpRedactErr(err, ep.APIKey)
	}
	return text, nil
}

// httpChat is Complete before the key is removed from its errors.
func httpChat(ctx context.Context, ep Endpoint, system, user string, onText func(string)) (string, error) {
	// temperature is left out: some hosted models reject it.
	payload, err := json.Marshal(struct {
		Model    string        `json:"model"`
		Messages []httpMessage `json:"messages"`
		Stream   bool          `json:"stream"`
	}{Model: ep.Model, Messages: []httpMessage{{"system", system}, {"user", user}}, Stream: true})
	if err != nil {
		return "", fmt.Errorf("encode the request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		strings.TrimRight(ep.BaseURL, "/")+"/chat/completions", bytes.NewReader(payload))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	if ep.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+ep.APIKey)
	}

	resp, err := httpClient.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	failed := resp.StatusCode < 200 || resp.StatusCode > 299
	// A server may ignore "stream" and answer with one JSON object.
	if kind, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type")); !failed && kind == "text/event-stream" {
		return httpStream(resp.Body, ep.APIKey, onText)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, httpReplyLimit+1))
	if err != nil {
		if failed {
			return "", fmt.Errorf("%s: read the reply: %w", resp.Status, err)
		}
		return "", fmt.Errorf("read the reply: %w", err)
	}
	if failed {
		return "", fmt.Errorf("%s: %s", resp.Status, httpErrorText(body, ep.APIKey))
	}
	if len(body) > httpReplyLimit {
		return "", errHTTPTooLarge
	}

	var reply struct {
		Choices []struct {
			Message httpMessage `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(body, &reply); err != nil {
		return "", fmt.Errorf("decode the reply: %w", err)
	}
	if len(reply.Choices) == 0 {
		return "", ErrNoAnswer
	}
	text := httpShown(reply.Choices[0].Message.Content)
	if text == "" {
		return "", ErrNoAnswer
	}
	return text, nil
}

// httpStream reads a reply sent as server-sent events. It is complete at
// "[DONE]" or once a chunk says why the model stopped; a stream that ends
// without either broke off.
func httpStream(body io.Reader, key string, onText func(string)) (string, error) {
	var text strings.Builder // its String does not copy
	var shown string
	finished := false
	lines := bufio.NewScanner(body) // drops the "\r" of a CRLF
	lines.Buffer(nil, httpReplyLimit)
	for lines.Scan() {
		data, ok := strings.CutPrefix(lines.Text(), "data:")
		if !ok {
			continue // a blank line, a comment or another field
		}
		data = strings.TrimSpace(data)
		if data == "[DONE]" {
			finished = true
			break
		}
		if data == "" {
			continue
		}
		var chunk struct {
			Error   any `json:"error"`
			Choices []struct {
				Delta        httpMessage `json:"delta"`
				FinishReason string      `json:"finish_reason"`
			} `json:"choices"`
		}
		if err := json.Unmarshal([]byte(data), &chunk); err != nil {
			if lines.Err() != nil {
				break // the line was cut off with the connection
			}
			return shown, fmt.Errorf("decode the reply: %w", err)
		}
		if chunk.Error != nil {
			return shown, errors.New(httpErrorText([]byte(data), key))
		}
		if len(chunk.Choices) == 0 {
			continue
		}
		finished = finished || chunk.Choices[0].FinishReason != ""
		text.WriteString(chunk.Choices[0].Delta.Content)
		if text.Len() > httpReplyLimit {
			return shown, errHTTPTooLarge
		}
		if now := httpShown(text.String()); now != shown {
			shown = now
			if onText != nil {
				onText(shown)
			}
		}
	}
	switch err := lines.Err(); {
	case finished && shown == "":
		return "", ErrNoAnswer
	case finished:
		return shown, nil
	case errors.Is(err, bufio.ErrTooLong):
		return shown, errHTTPTooLarge
	case err != nil:
		return shown, fmt.Errorf("read the reply: %w", err)
	}
	return shown, fmt.Errorf("the reply ended early: %w", io.ErrUnexpectedEOF)
}

// httpShown is the part of a reply, whole or still arriving, that may be shown:
// nothing of a leading <think> block, also while the block is open or its tag is
// incomplete.
func httpShown(text string) string {
	text = strings.TrimSpace(text)
	if strings.HasPrefix("<think>", text) { //nolint:gocritic // text may be only the start of the tag
		return ""
	}
	rest, ok := strings.CutPrefix(text, "<think>")
	if !ok {
		return text
	}
	_, after, _ := strings.Cut(rest, "</think>")
	return strings.TrimSpace(after)
}

// httpErrorText picks the message out of an error reply, in either of the two
// shapes servers use, and falls back to the start of the body. The result is
// one line of bounded length.
func httpErrorText(body []byte, key string) string {
	var reply struct {
		Error any `json:"error"`
	}
	if json.Unmarshal(body, &reply) == nil {
		switch e := reply.Error.(type) {
		case string:
			return httpClean(e, key, 500)
		case map[string]any:
			if msg, ok := e["message"].(string); ok {
				return httpClean(msg, key, 500)
			}
		}
	}
	return httpClean(string(body), key, 200)
}

// httpClean turns control characters into spaces and cuts s to at most limit
// bytes on a rune boundary. It redacts first, so the cut cannot leave half a
// key behind.
func httpClean(s, key string, limit int) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, httpRedact(s, key))
	if len(s) <= limit {
		return s
	}
	for !utf8.RuneStart(s[limit]) {
		limit--
	}
	return s[:limit]
}

// httpRedact hides the API key, also as JSON writes it with "/" escaped.
func httpRedact(s, key string) string {
	if key == "" {
		return s
	}
	return strings.NewReplacer(key, "[API key]", strings.ReplaceAll(key, "/", `\/`), "[API key]").Replace(s)
}

// httpRedactErr keeps err unless its text quotes the API key, as a server's
// status line, reply or redirect target can.
func httpRedactErr(err error, key string) error {
	if clean := httpRedact(err.Error(), key); clean != err.Error() {
		return httpRedactedError{clean, err}
	}
	return err
}

// httpRedactedError matches what the original error matches, without unwrapping to
// it: its text holds the key.
type httpRedactedError struct {
	text  string
	cause error
}

func (e httpRedactedError) Error() string        { return e.text }
func (e httpRedactedError) Is(target error) bool { return errors.Is(e.cause, target) }
