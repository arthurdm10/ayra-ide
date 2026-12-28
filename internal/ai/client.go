package ai

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// ErrNoAnswer reports a successful reply that carries no text to show.
var ErrNoAnswer = errors.New("the model returned no text")

// httpReplyLimit bounds the memory a misbehaving server can make the IDE use.
const httpReplyLimit = 1 << 20

// httpClient refuses redirects: a 307 would resend the prompt to a host the
// preview never named. Deadlines come from the request context.
var httpClient = &http.Client{
	CheckRedirect: func(req *http.Request, _ []*http.Request) error {
		return fmt.Errorf("refused redirect to %s", req.URL.Host)
	},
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
		return "", httpRedactErr(err, ep.APIKey)
	}
	req.Header.Set("Content-Type", "application/json")
	if ep.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+ep.APIKey)
	}

	resp, err := httpClient.Do(req)
	if err != nil {
		return "", httpRedactErr(err, ep.APIKey)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, httpReplyLimit+1))
	if err != nil {
		return "", fmt.Errorf("read the reply: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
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
// shapes servers use, and falls back to the start of the body.
func httpErrorText(body []byte, key string) string {
	// Redact before truncating, so a cut cannot leave half a key behind.
	text := httpRedact(string(body), key)
	var reply struct {
		Error any `json:"error"`
	}
	if json.Unmarshal([]byte(text), &reply) == nil {
		switch e := reply.Error.(type) {
		case string:
			return e
		case map[string]any:
			if msg, ok := e["message"].(string); ok {
				return msg
			}
		}
	}
	return strings.ToValidUTF8(text[:min(len(text), 200)], "")
}

// httpRedact hides the API key in text a server had a say in.
func httpRedact(s, key string) string {
	if key == "" {
		return s
	}
	return strings.ReplaceAll(s, key, "[API key]")
}

// httpRedactErr keeps err, and what errors.Is finds in it, unless its text
// quotes the API key, as a redirect target can.
func httpRedactErr(err error, key string) error {
	if clean := httpRedact(err.Error(), key); clean != err.Error() {
		return errors.New(clean)
	}
	return err
}
