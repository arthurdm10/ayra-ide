package ai

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestEnvPolicy(t *testing.T) {
	for value, locked := range map[string]bool{
		"": false, "on": false, "1": false, "true": false, " YES ": false, //nolint:gocritic // the padding is what is under test
		"off": true, "0": true, "false": true, "no": true, "disable": true, "garbage": true,
	} {
		p := EnvPolicy(func(k string) string {
			return map[string]string{"AYRA_AI": value, "AYRA_AI_API_KEY": " k "}[k]
		})
		assert.Equal(t, Policy{Locked: locked, APIKey: "k"}, p, "AYRA_AI=%q", value)
	}
}

func TestEndpointHostAndLocal(t *testing.T) {
	for base, want := range map[string]struct {
		host  string
		local bool
	}{
		"http://localhost:11434/v1":    {"localhost:11434", true},
		"http://127.0.0.1:1234/v1":     {"127.0.0.1:1234", true},
		"http://[::1]:8080/v1":         {"[::1]:8080", true},
		"https://api.example.com/v1":   {"api.example.com", false},
		"http://192.168.1.5:11434/v1":  {"192.168.1.5:11434", false},
		"http://localhost.evil.com/v1": {"localhost.evil.com", false},
		"::not a url":                  {"", false},
	} {
		ep := Endpoint{BaseURL: base}
		assert.Equal(t, want.host, ep.Host(), base)
		assert.Equal(t, want.local, ep.Local(), base)
	}
}
