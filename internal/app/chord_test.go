package app

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestValidateChord(t *testing.T) {
	t.Parallel()

	for in, want := range map[string]string{
		"Ctrl+Shift+F5":   "Ctrl+Shift+F5",
		"shift+ctrl+f5":   "Ctrl+Shift+F5",
		"ctrl + j":        "Ctrl+J",
		"alt+shift+f":     "Shift+Alt+F",
		"F9":              "F9",
		"Shift+F9":        "Shift+F9",
		"Ctrl++":          "Ctrl++",
		"Ctrl+Shift++":    "Ctrl+Shift++",
		"Ctrl+`":          "Ctrl+`",
		"ctrl+/":          "Ctrl+/",
		"ctrl+pageup":     "Ctrl+PageUp",
		"Alt+Left":        "Alt+Left",
		"Alt+Backspace":   "Alt+Backspace",
		"ctrl+tab":        "Ctrl+Tab",
		"Ctrl+Enter":      "Ctrl+Enter",
		"Alt+Space":       "Alt+Space",
		"Ctrl+Alt+Delete": "Ctrl+Alt+Delete",
	} {
		got, err := ValidateChord(in)
		assert.NoError(t, err, "%q", in)
		assert.Equal(t, want, got, "%q", in)
	}
}

func TestValidateChordRefuses(t *testing.T) {
	t.Parallel()

	for in, want := range map[string]string{
		"":                "not a shortcut",
		"Ctrl+":           "not a shortcut",
		"Hyper+F1":        "not a shortcut",
		"Ctrl+Ctrl+J":     "not a shortcut",
		"Ctrl+Foo":        "not a shortcut",
		"Ctrl+F13":        "not a shortcut",
		"Ctrl+\n":         "not a shortcut",
		"Ctrl+←":          "not a shortcut",
		"Ctrl+⎋":          "not a shortcut",
		"J":               "needs Ctrl or Alt",
		"Shift+J":         "needs Ctrl or Alt",
		"Tab":             "needs Ctrl or Alt",
		"Shift+Enter":     "needs Ctrl or Alt",
		"Left":            "needs Ctrl or Alt",
		"Ctrl+C":          "used for text editing",
		"Ctrl+Shift+Z":    "used for text editing",
		"Ctrl+Left":       "used for text editing",
		"Ctrl+Shift+Home": "used for text editing",
		"Ctrl+Backspace":  "used for text editing",
		"Ctrl+Space":      "used for text editing",
		"Ctrl+D":          "ends program input",
		"Ctrl+Alt+F3":     "reserved by the system",
	} {
		got, err := ValidateChord(in)
		assert.ErrorContains(t, err, want, "%q", in)
		assert.Empty(t, got, "%q", in)
	}
}
