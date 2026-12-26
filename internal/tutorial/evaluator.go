package tutorial

import (
	"cmp"
	"math"
	"slices"
	"strings"

	"github.com/arthurdm10/ayra-ide/internal/lang"
)

// Inputs is the latest known state of the learner's program used to evaluate a
// step's objectives and predictions. The zero value means unknown.
type Inputs struct {
	Assembler   string // the selected one, which decides how Text and BuiltSource read
	EntryFile   string
	Built       bool // the entry file has been built since the lesson opened
	BuildOK     bool
	BuiltSource string // text of that build
	TestsPassed int
	TestsTotal  int
	Breakpoints map[string][]int  // document ID -> 1-based lines
	Text        map[string]string // document ID -> current text, for anchors
	Stopped     bool              // paused at a live stop
	StopDoc     string
	StopLine    int
	Signal      string            // crash signal, "" when the stop is not a crash
	Branch      *bool             // whether the jump at the stop is taken; nil when it is no jump
	Values      map[string]uint64 // evaluated expressions; a failed one is absent
}

// Exprs lists the distinct GDB expressions that Evaluate and Reveal need at the
// current stop. waiting is the objective ID whose prediction awaits its reveal,
// or "".
func Exprs(step Step, in Inputs, passed map[string]bool, waiting string) []string {
	if !in.Stopped {
		return nil
	}
	var out []string
	add := func(expr string) {
		if expr != "" && !slices.Contains(out, expr) {
			out = append(out, expr)
		}
	}
	for _, o := range step.Objectives {
		if passed[o.ID] {
			continue
		}
		if o.Check.Kind == "stopped_expr" {
			if o.Check.Anchor == nil || matchesStop(*o.Check.Anchor, in) {
				add(o.Check.Expr)
			}
			continue
		}
		if o.Check.Kind == "predict" && waiting != "" && o.ID == waiting && o.Check.Answer != "branch" {
			if o.Check.RevealAt == nil || matchesStop(*o.Check.RevealAt, in) {
				add(o.Check.Expr)
			}
		}
	}
	return out
}

// Evaluate returns the IDs of objectives in step that pass under in and are not
// already in passed. It never returns a predict objective.
func Evaluate(step Step, in Inputs, passed map[string]bool) []string {
	var newly []string
	for _, o := range step.Objectives {
		if passed[o.ID] || o.Check.Kind == "predict" {
			continue
		}
		if checkPasses(o.Check, in) {
			newly = append(newly, o.ID)
		}
	}
	return newly
}

func checkPasses(c Check, in Inputs) bool {
	switch c.Kind {
	case "builds":
		return in.Built && in.BuildOK
	case "source_uses":
		if !in.Built {
			return false
		}
		start, end := 0, math.MaxInt
		if c.InLabel != "" {
			var ok bool
			if start, end, ok = labelBody(in.EntryFile, in.BuiltSource, c.InLabel, in.Assembler); !ok {
				return false
			}
		}
		found := sourceUsesMnemonic(in.BuiltSource, c.Mnemonic, in.Assembler, start, end)
		if c.Negate {
			return !found
		}
		return found
	case "tests_pass":
		return in.TestsTotal > 0 && in.TestsPassed == in.TestsTotal
	case "breakpoint_at":
		if c.Anchor == nil {
			return false
		}
		doc := cmp.Or(c.Anchor.File, in.EntryFile)
		line, ok := Resolve(*c.Anchor, doc, in.Text[doc], in.Assembler)
		if !ok {
			return false
		}
		return slices.Contains(in.Breakpoints[doc], line)
	case "stopped_at":
		if !in.Stopped || c.Anchor == nil {
			return false
		}
		if !matchesStop(*c.Anchor, in) {
			return false
		}
		if c.Signal != "" && in.Signal != c.Signal {
			return false
		}
		return true
	case "stopped_expr":
		if !in.Stopped {
			return false
		}
		if c.Anchor != nil && !matchesStop(*c.Anchor, in) {
			return false
		}
		val, ok := in.Values[c.Expr]
		return ok && val != 0
	default:
		return false
	}
}

func matchesStop(a Anchor, in Inputs) bool {
	doc := cmp.Or(a.File, in.EntryFile)
	if doc == "" || doc != in.StopDoc {
		return false
	}
	line, ok := Resolve(a, doc, in.Text[doc], in.Assembler)
	return ok && line == in.StopLine
}

// labelBody returns the rune range of src from label to the next label that is
// not local. label itself must not be local, as such a name can repeat.
func labelBody(docID, src, label, assembler string) (start, end int, ok bool) {
	for _, sym := range lang.ExtractOutline(docID, src, assembler) {
		// The outline lists GAS numeric labels such as "1" as global ones.
		if sym.Kind != lang.SymbolLabel || sym.Name[0] >= '0' && sym.Name[0] <= '9' {
			continue
		}
		if ok {
			return start, sym.Start, true
		}
		if sym.Name == label {
			start, ok = sym.End, true
		}
	}
	return start, math.MaxInt, ok
}

// sourceUsesMnemonic reports whether an instruction in the rune range
// [start, end) of src is mnemonic.
func sourceUsesMnemonic(src, mnemonic, assembler string, start, end int) bool {
	if src == "" || mnemonic == "" {
		return false
	}
	tokens := lang.TokenizeX86(src, assembler)
	runes := []rune(src)
	for _, tok := range tokens {
		if tok.Start < start || tok.Start >= end {
			continue
		}
		if tok.Kind != lang.TokenMnemonic && tok.Kind != lang.TokenUnusualMnemonic {
			continue
		}
		if strings.EqualFold(string(runes[tok.Start:tok.End]), mnemonic) {
			return true
		}
	}
	return false
}
