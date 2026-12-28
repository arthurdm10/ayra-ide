package lang

import (
	"math/rand/v2"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/require"
)

// splitPerRune is split as it was before it skipped the rest of a word: every
// character goes through step.
func (s *codeScanner) splitPerRune(ln *codeLine, raw string) {
	ln.fixed = s.block != blockNone || s.continued || s.joinsString()
	s.startLine()
	ln.raw, ln.stmts = raw, ln.stmts[:0]
	ln.comment, ln.block, ln.goesOn = "", false, false
	inLiteral := s.quote != 0 // still in the one from the line before
	var (
		code, text strings.Builder // the statement so far, if it has a comment in it
		from       int             // where the statement starts in raw
		col, start int             // characters before the current one and before from
		blockStart int
	)
	flush := func(end int) {
		st := statement{code: raw[from:end], text: raw[from:end], col: start}
		if code.Len() > 0 {
			st.code, st.text = code.String(), text.String()
			code.Reset()
			text.Reset()
		}
		ln.stmts = append(ln.stmts, st)
	}
	for i, r := range raw {
		class := s.step(r, byteAfter(raw, i))
		if ln.block && (class == textComment || s.begins || class != textBlockComment && r != ' ' && r != '\t' && r != '\r') {
			ln.fixed = true
		}
		if inLiteral = inLiteral && class == textLiteral && !s.begins; inLiteral {
			// Not code, and without its opening quote it would be read as such.
			_, size := utf8.DecodeRuneInString(raw[i:])
			from, start = i+size, col+1
		}
		switch class {
		case textSeparator:
			flush(i)
			from, start = i+1, col+1
		case textComment:
			flush(i)
			ln.comment, ln.block, ln.goesOn = raw[i:], false, !s.begins
			if strings.HasSuffix(strings.TrimSuffix(raw, "\r"), `\`) {
				s.step('\\', 0) // the rest of the comment says nothing else
			}
			ln.fixed = ln.fixed || s.continued
			return
		case textBlockComment:
			if s.begins || !ln.block {
				blockStart = i
			}
			_, size := utf8.DecodeRuneInString(raw[i:])
			ln.block = true
			ln.comment = raw[blockStart : i+size]
			if code.Len() == 0 {
				if strings.TrimSpace(raw[from:i]) == "" {
					from, start = i+size, col+1 // nothing to blank out yet
					break
				}
				code.WriteString(raw[from:i])
				text.WriteString(raw[from:i])
			}
			code.WriteByte(' ')
			if s.begins {
				text.WriteByte(' ')
			}
		default:
			if code.Len() > 0 {
				code.WriteRune(r)
				text.WriteRune(r)
			}
		}
		col++
	}
	flush(len(raw))
	ln.fixed = ln.fixed || s.block != blockNone || s.continued || s.joinsString()
}

// split must read any line as stepping it character by character does, and
// leave the scanner as that would.
func TestSplitMatchesSteppingEveryCharacter(t *testing.T) {
	pieces := []string{
		"a", "mov", "rax", "1", "_", ".", "$", "%", " ", " ", "\t", "\r", "\n", "\n", ",", ":",
		";", "#", "/", "/", "*", "*", "\"", "'", "`", "\\", "é", "€", "😀", "label", ".ascii", "x.y_1",
	}
	rng := rand.New(rand.NewPCG(1, 2))
	for range 30_000 {
		var b strings.Builder
		for range rng.IntN(40) {
			b.WriteString(pieces[rng.IntN(len(pieces))])
		}
		src := b.String()
		for _, rules := range []dialect{dialectGAS, dialectNASM, dialectNeutral} {
			for _, join := range []bool{false, true} {
				got, want := newCodeScanner(rules), newCodeScanner(rules)
				got.joinStrings, want.joinStrings = join, join
				var gl, wl codeLine
				for raw := range strings.SplitSeq(src, "\n") {
					got.split(&gl, raw)
					want.splitPerRune(&wl, raw)
					require.Equal(t, wl, gl, "rules %d: %q in %q", rules, raw, src)
					require.Equal(t, want, got, "rules %d: state after %q in %q", rules, raw, src)
				}
			}
		}
	}
}
