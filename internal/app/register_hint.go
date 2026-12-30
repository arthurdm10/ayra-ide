package app

import (
	"fmt"
	"strings"

	"github.com/arthurdm10/ayra-ide/internal/lang"
)

// registerHint says how to write the first register in expr that GDB would not
// read as one, or returns "". Without its "$" a register is a symbol to GDB,
// which then refuses the breakpoint; an unknown "$name" is an empty variable. It
// is a hint, not an error: a program can have a symbol named like a register.
func registerHint(expr string) string {
	var quote byte
	for i := 0; i < len(expr); i++ {
		switch c := expr[i]; {
		case quote != 0:
			if c == '\\' {
				i++
			} else if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		case isWordByte(c):
			start := i
			for i+1 < len(expr) && isWordByte(expr[i+1]) {
				i++
			}
			word, before := expr[start:i+1], strings.TrimRight(expr[:start], " \t")
			if strings.HasSuffix(before, ".") || strings.HasSuffix(before, "->") {
				continue // a field
			}
			name, ok := gdbRegister(strings.TrimPrefix(word, "$"))
			switch {
			case !ok || word == "$"+name:
			case word[0] == '$':
				return fmt.Sprintf("GDB does not know %s: write $%s", word, name)
			default:
				return "GDB needs a $ before a register: write $" + name
			}
		}
	}
	return ""
}

func isWordByte(c byte) bool {
	return c == '_' || c == '$' || '0' <= c && c <= '9' || 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z'
}

// gdbRegister returns GDB's name of the register that word names in source code.
func gdbRegister(word string) (string, bool) {
	name := strings.ToLower(word)
	if n := len(name) - 1; n > 0 && (name[n] == 'b' || name[n] == 'l') {
		// GDB calls the low byte of r8 r8l, the assemblers r8b.
		if _, ok := lang.LookupRegister(name[:n] + "b"); ok && name[0] == 'r' {
			return name[:n] + "l", true
		}
	}
	if _, ok := lang.LookupRegister(name); !ok {
		return "", false
	}
	switch name {
	case "rflags":
		return "eflags", true
	case "eip":
		return "rip", true
	}
	return name, true
}
