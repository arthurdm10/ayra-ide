package ai

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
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
// A reply with no text is ErrNoAnswer, and context errors stay matchable with
// errors.Is. Redirects, non-2xx statuses and replies over 1 MiB fail. ep.APIKey
// never appears in the error text.
func Complete(ctx context.Context, ep Endpoint, system, user string) (string, error) {
	text, err := httpChat(ctx, ep, system, user)
	if err != nil {
		return "", httpRedactErr(err, ep.APIKey)
	}
	return text, nil
}

// httpChat is Complete before the key is removed from its errors.
func httpChat(ctx context.Context, ep Endpoint, system, user string) (string, error) {
	// temperature is left out: some hosted models reject it.
	payload, err := json.Marshal(struct {
		Model    string        `json:"model"`
		Messages []httpMessage `json:"messages"`
		Stream   bool          `json:"stream"`
	}{Model: ep.Model, Messages: []httpMessage{{"system", system}, {"user", user}}})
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
	body, err := io.ReadAll(io.LimitReader(resp.Body, httpReplyLimit+1))
	failed := resp.StatusCode < 200 || resp.StatusCode > 299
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
		return "", errors.New("the reply is larger than 1 MiB")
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
	text := strings.TrimSpace(reply.Choices[0].Message.Content)
	if rest, ok := strings.CutPrefix(text, "<think>"); ok {
		if _, after, closed := strings.Cut(rest, "</think>"); closed {
			text = strings.TrimSpace(after)
		}
	}
	if text == "" {
		return "", ErrNoAnswer
	}
	return text, nil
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
