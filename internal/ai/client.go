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

// httpText is the content of a reply: a string, or a list of parts of which only
// the text counts. The thinking of a reasoning model is another kind of part.
type httpText string

// UnmarshalJSON takes either form, and null as no text.
func (t *httpText) UnmarshalJSON(b []byte) error {
	var s string
	if json.Unmarshal(b, &s) == nil {
		*t = httpText(s)
		return nil
	}
	var parts []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if err := json.Unmarshal(b, &parts); err != nil {
		return err
	}
	var text strings.Builder
	for _, p := range parts {
		if p.Type == "text" {
			text.WriteString(p.Text)
		}
	}
	*t = httpText(text.String())
	return nil
}

// httpChoice is the answer in a reply: Message in a plain one, Delta in each
// chunk of a stream.
type httpChoice struct {
	Message struct {
		Content httpText `json:"content"`
	} `json:"message"`
	Delta struct {
		Content httpText `json:"content"`
	} `json:"delta"`
	FinishReason string `json:"finish_reason"`
}

// httpCutOff is the error for an answer that the server ended before the model
// was done, else nil. Every other reason ends a whole answer: servers have their
// own words for "stop".
func httpCutOff(finishReason string) error {
	switch finishReason {
	case "length":
		return errors.New("the answer reached the length limit and was cut off")
	case "content_filter":
		return errors.New("a content filter cut the answer off")
	}
	return nil
}

// Complete sends one system and one user message and returns the reply text,
// without a leading <think> block.
//
// It asks for a stream of server-sent events and also takes a plain JSON reply.
// A server that refuses the request with 400, 422 or 501 is asked once more
// without the stream; no other failure makes a second request. onResend, when
// not nil, is called before that one: the prompt and the key go out again. For
// a stream,
// onText, when not nil, gets all the text so far each time it grows, on this
// goroutine; nothing of a <think> block is passed on.
//
// A stream that fails, and an answer that the server cut off, return the text
// received together with the error. A reply with no text is ErrNoAnswer, and
// context errors stay matchable with errors.Is. Redirects, non-2xx statuses and
// replies over 1 MiB fail; of a stream, the text and each line are limited, not
// the framing around them. ep.APIKey never appears in the error text.
func Complete(ctx context.Context, ep Endpoint, system, user string, onText func(string), onResend func()) (string, error) {
	text, err := httpChat(ctx, ep, system, user, true, onText, onResend)
	if err != nil {
		return text, httpRedactErr(err, ep.APIKey)
	}
	return text, nil
}

// httpChat is Complete before the key is removed from its errors. stream is
// false for the second request.
func httpChat(ctx context.Context, ep Endpoint, system, user string, stream bool, onText func(string), onResend func()) (string, error) {
	// temperature is left out: some hosted models reject it.
	payload, err := json.Marshal(struct {
		Model    string        `json:"model"`
		Messages []httpMessage `json:"messages"`
		Stream   bool          `json:"stream"`
	}{Model: ep.Model, Messages: []httpMessage{{"system", system}, {"user", user}}, Stream: stream})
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
	reply := bufio.NewReader(resp.Body)
	// A server may ignore "stream" and answer with one JSON object.
	kind, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if !failed && (kind == "text/event-stream" || httpStartsStream(reply)) {
		return httpStream(reply, ep.APIKey, onText)
	}
	body, err := io.ReadAll(io.LimitReader(reply, httpReplyLimit+1))
	if err != nil {
		if failed {
			return "", fmt.Errorf("%s: read the reply: %w", resp.Status, err)
		}
		return "", fmt.Errorf("read the reply: %w", err)
	}
	if failed {
		switch resp.StatusCode {
		case http.StatusBadRequest, http.StatusUnprocessableEntity, http.StatusNotImplemented:
			// A server that cannot stream may refuse the request instead of
			// ignoring "stream".
			if stream {
				_ = resp.Body.Close()
				if onResend != nil {
					onResend()
				}
				return httpChat(ctx, ep, system, user, false, onText, onResend)
			}
		}
		return "", fmt.Errorf("%s: %s", resp.Status, httpErrorText(body, ep.APIKey))
	}
	if len(body) > httpReplyLimit {
		return "", errHTTPTooLarge
	}

	var answer struct {
		Choices []httpChoice `json:"choices"`
	}
	if err := json.Unmarshal(body, &answer); err != nil {
		return "", fmt.Errorf("decode the reply: %w", err)
	}
	if len(answer.Choices) == 0 {
		return "", ErrNoAnswer
	}
	text := httpShown(string(answer.Choices[0].Message.Content))
	if err := httpCutOff(answer.Choices[0].FinishReason); err != nil {
		return text, err
	}
	if text == "" {
		return "", ErrNoAnswer
	}
	return text, nil
}

// httpStartsStream reports whether a reply begins as server-sent events do and
// no JSON does: a proxy may send a stream without its Content-Type. It reads no
// more than the first field name.
func httpStartsStream(reply *bufio.Reader) bool {
	start, _ := reply.Peek(len("\ufeffevent:")) // an error comes again at the next read
	start = bytes.TrimPrefix(start, []byte("\ufeff"))
	for _, field := range []string{"data:", "event:", ":"} {
		if bytes.HasPrefix(start, []byte(field)) {
			return true
		}
	}
	return false
}

// httpLine ends a line at "\n" or "\r": an event stream may use either, or
// both. Of "\r\n" it makes an empty line more, which is skipped as a blank one.
func httpLine(data []byte, atEOF bool) (advance int, token []byte, err error) {
	if i := bytes.IndexAny(data, "\r\n"); i >= 0 {
		return i + 1, data[:i], nil
	}
	if atEOF && len(data) > 0 {
		return len(data), data, nil
	}
	return 0, nil, nil
}

// httpStream reads a reply sent as server-sent events. It is complete at
// "[DONE]" or once a chunk says why the model stopped, whatever follows; a
// stream that ends without either broke off.
func httpStream(body io.Reader, key string, onText func(string)) (string, error) {
	var text strings.Builder // its String does not copy
	var shown string
	var cut error
	finished, failing := false, false
	lines := bufio.NewScanner(body)
	lines.Buffer(nil, httpReplyLimit)
	lines.Split(httpLine)
	for lines.Scan() {
		// A stream may start with a byte order mark.
		field, data, _ := strings.Cut(strings.TrimPrefix(lines.Text(), "\ufeff"), ":")
		data = strings.TrimSpace(data)
		if field == "event" {
			failing = data == "error"
		}
		if field == "error" || field == "data" && failing {
			// Not every server reports a failure as a chunk with an "error" key.
			return shown, errors.New(httpErrorText([]byte(data), key))
		}
		if field != "data" || data == "" {
			continue // a blank line, a comment or another field
		}
		if data == "[DONE]" {
			finished = true
			break
		}
		var chunk struct {
			Error   any          `json:"error"`
			Choices []httpChoice `json:"choices"`
		}
		if err := json.Unmarshal([]byte(data), &chunk); err != nil {
			if !lines.Scan() {
				break // the last line: the reply ended or broke off within it
			}
			return shown, fmt.Errorf("decode the reply: %w", err)
		}
		if chunk.Error != nil {
			return shown, errors.New(httpErrorText([]byte(data), key))
		}
		if len(chunk.Choices) == 0 {
			continue
		}
		choice := chunk.Choices[0]
		text.WriteString(string(choice.Delta.Content))
		if text.Len() > httpReplyLimit {
			return shown, errHTTPTooLarge
		}
		if now := httpShown(text.String()); now != shown {
			shown = now
			if onText != nil {
				onText(shown)
			}
		}
		if choice.FinishReason != "" {
			finished, cut = true, httpCutOff(choice.FinishReason)
			break
		}
	}
	switch err := lines.Err(); {
	case cut != nil:
		return shown, cut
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
