// Package ai owns the optional "Explain with AI" backend: the HTTP client, the
// CLI runner, the prompt and the cross-check of the answer. It imports no UI
// code and never makes a request on its own initiative: the caller decides when
// something is sent.
package ai

import (
	"net"
	"net/url"
	"strings"
)

// Policy is what the process environment says about AI Explain.
type Policy struct {
	Locked bool   // AYRA_AI is set to something other than on/1/true/yes
	APIKey string // AYRA_AI_API_KEY, trimmed; "" sends no Authorization header
}

// EnvPolicy reads the policy through getenv (os.Getenv in production). An
// unrecognized AYRA_AI value locks AI off, so a typo fails closed.
func EnvPolicy(getenv func(string) string) Policy {
	p := Policy{APIKey: strings.TrimSpace(getenv("AYRA_AI_API_KEY"))}
	switch strings.ToLower(strings.TrimSpace(getenv("AYRA_AI"))) {
	case "", "on", "1", "true", "yes":
	default:
		p.Locked = true
	}
	return p
}

// Endpoint is an OpenAI-compatible server and the model to ask there. BaseURL
// includes the version prefix, such as "http://localhost:11434/v1".
type Endpoint struct{ BaseURL, Model, APIKey string }

// Host is the destination to show the user before anything is sent, such as
// "localhost:11434". It is "" when BaseURL does not parse.
func (e Endpoint) Host() string {
	u, err := url.Parse(e.BaseURL)
	if err != nil {
		return ""
	}
	return u.Host
}

// Encrypted reports whether the connection is https. An unparsable URL is not.
func (e Endpoint) Encrypted() bool {
	u, err := url.Parse(e.BaseURL)
	return err == nil && u.Scheme == "https"
}

// Local reports whether the prompt stays on this machine: the host is
// "localhost" or a loopback IP. Anything else, including an unparsable URL,
// counts as remote.
func (e Endpoint) Local() bool {
	u, err := url.Parse(e.BaseURL)
	if err != nil {
		return false
	}
	host := u.Hostname()
	return host == "localhost" || net.ParseIP(host).IsLoopback()
}
