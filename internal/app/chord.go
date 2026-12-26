package app

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

var (
	errChordBare    = errors.New("needs Ctrl or Alt")
	errChordEditing = errors.New("used for text editing")
	errChordEOF     = errors.New("ends program input")
	errChordSystem  = errors.New("reserved by the system")
)

// namedKeys are the key names longer than one character, apart from F1 to F12.
var namedKeys = []string{
	"Enter", "Tab", "Space", "Left", "Right", "Up", "Down",
	"Home", "End", "PageUp", "PageDown", "Backspace", "Delete",
}

// keyGlyphs are the names the UI toolkit gives keys that have a name here.
// Accepting them would let "Ctrl+←" past the rules for "Ctrl+Left".
const keyGlyphs = "←→↑↓⏎⌤⎋⇱⇲⌫⌦⇞⇟⌘"

// editingKeys move the caret or delete text, by word when Ctrl is held.
var editingKeys = []string{"Left", "Right", "Up", "Down", "Home", "End", "Backspace", "Delete"}

// ctrlEditingKeys are the text-field commands with Ctrl alone.
var ctrlEditingKeys = []string{"A", "C", "V", "X", "Y", "Z", "Space"}

// ValidateChord returns s in the form Command.Key uses, such as "Ctrl+Shift+F5",
// accepting modifiers and key names in any case and order. It refuses a chord
// that is malformed, that would fire while the user types, or that a text field
// or the system owns; the error is a short reason to show the user.
func ValidateChord(s string) (string, error) {
	mods, name, ok := splitChord(s)
	if !ok {
		return "", fmt.Errorf("not a shortcut: %q", s)
	}
	ctrl, shift, alt := mods[0], mods[1], mods[2]
	fkey := isFunctionKey(name)
	switch {
	case !ctrl && !alt && !fkey:
		return "", errChordBare
	case ctrl && alt && fkey:
		return "", errChordSystem
	case !alt && slices.Contains(editingKeys, name),
		ctrl && !alt && !shift && slices.Contains(ctrlEditingKeys, name),
		ctrl && !alt && shift && name == "Z":
		return "", errChordEditing
	case ctrl && !alt && !shift && name == "D":
		return "", errChordEOF
	}
	var b strings.Builder
	for i, m := range chordModifiers {
		if mods[i] {
			b.WriteString(m + "+")
		}
	}
	return b.String() + name, nil
}

var chordModifiers = [...]string{"Ctrl", "Shift", "Alt"}

// splitChord reads the modifiers, in chordModifiers order, and the key name.
func splitChord(s string) (mods [len(chordModifiers)]bool, name string, ok bool) {
	s = strings.TrimSpace(s)
	// The plus key is the one name that contains the separator.
	rest, plus := strings.CutSuffix(s, "+")
	if plus {
		if rest != "" && !strings.HasSuffix(rest, "+") {
			return mods, "", false
		}
		s = rest + "plus"
	}
	parts := strings.Split(s, "+")
	last := len(parts) - 1
	for _, p := range parts[:last] {
		i := slices.IndexFunc(chordModifiers[:], func(m string) bool { return strings.EqualFold(m, strings.TrimSpace(p)) })
		if i < 0 || mods[i] {
			return mods, "", false
		}
		mods[i] = true
	}
	if plus {
		return mods, "+", true
	}
	name, ok = keyName(strings.TrimSpace(parts[last]))
	return mods, name, ok
}

func keyName(s string) (string, bool) {
	if r, n := utf8.DecodeRuneInString(s); n > 0 && n == len(s) {
		return strings.ToUpper(s), r != utf8.RuneError && unicode.IsGraphic(r) && !strings.ContainsRune(keyGlyphs, r)
	}
	if up := strings.ToUpper(s); isFunctionKey(up) {
		return up, true
	}
	if i := slices.IndexFunc(namedKeys, func(k string) bool { return strings.EqualFold(k, s) }); i >= 0 {
		return namedKeys[i], true
	}
	return "", false
}

func isFunctionKey(name string) bool {
	switch name {
	case "F1", "F2", "F3", "F4", "F5", "F6", "F7", "F8", "F9", "F10", "F11", "F12":
		return true
	}
	return false
}
