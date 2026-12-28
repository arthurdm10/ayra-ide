package main

import (
	"os"
	"os/exec"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/arthurdm10/ayra-ide/internal/ai"
)

func TestTakeAIPolicyHidesKeyFromChildren(t *testing.T) {
	t.Setenv("AYRA_AI", "off")
	t.Setenv("AYRA_AI_API_KEY", "sk-secret")
	assert.Equal(t, ai.Policy{Locked: true, APIKey: "sk-secret"}, takeAIPolicy())

	_, set := os.LookupEnv("AYRA_AI_API_KEY")
	assert.False(t, set)
	out, err := exec.CommandContext(t.Context(), "/bin/sh", "-c", "export -p").Output()
	require.NoError(t, err)
	assert.Contains(t, string(out), "AYRA_AI", "the child inherits the rest")
	assert.NotContains(t, string(out), "AYRA_AI_API_KEY")
	assert.NotContains(t, string(out), "sk-secret")
}
