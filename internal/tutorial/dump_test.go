package tutorial

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestDumpLessonText writes every text a learner can see, per lesson and
// syntax, into the directory named by LESSON_DUMP. Comparing two dumps shows
// what an edit changed for each assembler. It returns instead of skipping,
// because make ci fails on a skipped test.
func TestDumpLessonText(t *testing.T) {
	dir := os.Getenv("LESSON_DUMP")
	if dir == "" {
		return
	}
	_, lessons, err := LoadEmbedded()
	require.NoError(t, err)
	for _, l := range lessons {
		for _, v := range l.Variants {
			name := filepath.Join(dir, l.PackID, l.Dir+"."+v.Syntax+".txt")
			require.NoError(t, os.MkdirAll(filepath.Dir(name), 0o755))
			var b strings.Builder
			dumpVariant(&b, v)
			require.NoError(t, os.WriteFile(name, []byte(b.String()), 0o644))
		}
	}
}

// dumpVariant writes the texts and file names that differ between syntaxes,
// one quoted value per line. It leaves out everything else, so a new field
// does not change the dump.
func dumpVariant(b *strings.Builder, v Variant) {
	line := func(key, value string) { fmt.Fprintf(b, "%s: %q\n", key, value) }
	for _, s := range v.Steps {
		line("step", s.ID)
		line("title", s.Title)
		for _, block := range s.Body {
			if block.Code {
				line("code", block.Text)
			} else {
				line("text", block.Text)
			}
		}
		for _, h := range s.Hints {
			line("hint", h)
		}
		for _, a := range s.Highlights {
			line("highlight", a.File)
		}
		for _, o := range s.Objectives {
			line("objective", o.ID)
			line("label", o.Label)
			line("expr", o.Check.Expr)
			line("prompt", o.Check.Prompt)
			line("explain", o.Check.Explain)
			for _, a := range []*Anchor{o.Check.Anchor, o.Check.AskAt, o.Check.RevealAt} {
				if a != nil {
					line("anchor", a.File)
				}
			}
		}
	}
	for _, src := range v.Sources {
		line("source", src.Title)
		line("url", src.URL)
	}
}
