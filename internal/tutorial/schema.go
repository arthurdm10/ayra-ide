// Package tutorial loads and validates the embedded lesson packs, resolves
// source anchors across learner edits, evaluates step objectives and
// predictions from plain runtime values, materializes lesson folders, and
// stores progress.
//
// It is pure Go and intentionally imports no UI packages, internal/toolchain,
// or internal/debug so lesson logic stays decoupled and testable without a
// display server or debugger.
//
// Lesson text is written once for both assemblers. Where the wording differs,
// both versions sit next to each other:
//
//   - {{gas:...}}{{nasm:...}} holds the two wordings. The halves are adjacent,
//     in that order, and either may be empty, but not the whole text. A page
//     takes markers, and so do a step's title and hints and an objective's
//     label, expr, prompt, explain and wrong_explain texts. Every other string in lesson.json and
//     pack.json rejects them, and so does a code block. A "}" may not follow a
//     marker directly.
//   - A code block that differs is written twice: a fence tagged gas directly
//     followed by one tagged nasm in the same language ("```asm gas", then
//     "```asm nasm"). The tag follows the language and never replaces it. An
//     empty one shows nothing, for an example only the other assembler needs.
//   - File names are written as GAS has them (main.s). The loader renames them
//     to the file with the same stem in the other variant's folder. A wording
//     for NASM alone may use its own names (main.asm).
//   - A source in lesson.json with "syntax" set is listed for that assembler
//     only. Each assembler needs at least one.
//
// Double braces are reserved for markers: a stray "{{" or "}}" fails the load.
//
// Step bodies, and only they, take some inline markup: `code`, **bold** and
// list items on lines starting "- ", which indented lines continue. It does not
// nest, and a marker without its partner stays as text. Titles, hints, labels
// and predictions show the markers literally.
package tutorial

import "slices"

// Pack is an embedded collection of ordered lessons.
type Pack struct {
	SchemaVersion int      `json:"schema_version"`
	ID            string   `json:"id"`
	Title         string   `json:"title"`
	Lessons       []string `json:"lessons"`
}

// Lesson is one multi-step tutorial loaded from a pack directory.
type Lesson struct {
	ID         string    `json:"id"`
	Title      string    `json:"title"`
	Summary    string    `json:"summary"`
	Difficulty string    `json:"difficulty"`
	Steps      []Step    `json:"steps"`
	Sources    []Source  `json:"sources"`
	PackID     string    `json:"-"`
	PackTitle  string    `json:"-"`
	Dir        string    `json:"-"`
	Variants   []Variant `json:"-"`
}

// Source credits one public resource that informed a lesson.
type Source struct {
	Title    string `json:"title"`
	Author   string `json:"author"`
	URL      string `json:"url"`
	Archived string `json:"archived,omitempty"`
	License  string `json:"license"`
	Accessed string `json:"accessed"`
	UsedFor  string `json:"used_for"`
	Adapted  bool   `json:"adapted,omitzero"`
	// Syntax limits the source to one assembler's version of the lesson, "gas"
	// or "nasm". Empty lists it for both.
	Syntax string `json:"syntax,omitempty"`
}

// Step is one guided stage inside a lesson.
type Step struct {
	ID         string   `json:"id"`
	Title      string   `json:"title"`
	BodyFile   string   `json:"body_file"`
	Highlights []Anchor `json:"highlights,omitempty"`
	// FocusTarget is the panel to point at: editor, registers, stack, memory,
	// console, simd, watch, trace or disasm. Empty points at none.
	FocusTarget string `json:"focus_target,omitempty"`
	// OpenFile names a starter file for the step to show, as GAS has it. The
	// loader renames it for the variant.
	OpenFile   string      `json:"open_file,omitempty"`
	Objectives []Objective `json:"objectives"`
	Hints      []string    `json:"hints,omitempty"`
	Body       []Block     `json:"-"`
}

// HasTestObjective reports whether any objective of s is checked by running
// the lesson's tests.
func (s Step) HasTestObjective() bool {
	return slices.ContainsFunc(s.Objectives, func(o Objective) bool { return o.Check.Kind == "tests_pass" })
}

// Objective is one checklist item checked by a single Check rule.
type Objective struct {
	ID       string `json:"id"`
	Label    string `json:"label"`
	Optional bool   `json:"optional,omitzero"`
	Check    Check  `json:"check"`
}

// Anchor locates a source line across learner edits by comment marker, label,
// or fallback 1-based line number.
type Anchor struct {
	File   string `json:"file,omitempty"`
	Marker string `json:"marker,omitempty"`
	Label  string `json:"label,omitempty"`
	Offset int    `json:"offset,omitzero"`
	Line   int    `json:"line,omitzero"`
}

// Check defines the verification rule for one objective.
type Check struct {
	Kind     string `json:"kind"`
	Mnemonic string `json:"mnemonic,omitempty"`
	Negate   bool   `json:"negate,omitzero"`
	// InLabel limits source_uses to the function at this label. It runs to the
	// next label that the file calls or declares global, to _start, to a change
	// of section or to the end; other labels are part of it. A function reached
	// only through its address is not seen as a new one. Without the label the
	// check fails, even with Negate.
	InLabel  string  `json:"in_label,omitempty"`
	Anchor   *Anchor `json:"anchor,omitempty"`
	Signal   string  `json:"signal,omitempty"`
	Expr     string  `json:"expr,omitempty"`
	AskAt    *Anchor `json:"ask_at,omitempty"`
	RevealAt *Anchor `json:"reveal_at,omitempty"`
	Prompt   string  `json:"prompt,omitempty"`
	// Answer is what the learner predicts: "value" (a 64-bit integer), "uint"
	// (the same, shown unsigned), "float" (a double) or "branch". Expr gives the
	// 64 bits of a double as an integer: $xmm0.v2_int64[0] or *(long*)&total.
	Answer string `json:"answer,omitempty"`
	// Tolerance is how far a "float" answer may be from the actual value. At 0
	// they must be equal.
	Tolerance float64 `json:"tolerance,omitzero"`
	Explain   string  `json:"explain,omitempty"`
	// WrongExplain replaces Explain for particular wrong predictions. After
	// loading, its keys are in the form ParseAnswer returns.
	WrongExplain map[string]string `json:"wrong_explain,omitempty"`
}

// Variant holds one assembler dialect's starter and solution files.
type Variant struct {
	Syntax    string            // "gas" or "nasm"
	EntryFile string            // from the variant's .ayra.json
	Files     map[string][]byte // starter files, .ayra.json and tests/ included, solution/ excluded
	Solution  map[string][]byte // files under solution/, relative to it
	Steps     []Step            // the lesson's steps, worded for this syntax
	Sources   []Source          // the lesson's sources, plus those of this syntax
}

// InlineSpan is a run of prose in one style.
type InlineSpan struct {
	Text   string
	Code   bool
	Bold   bool
	Bullet bool // the marker of a list item, set only on the first span
}

// Block is one rendered unit of a step body: either a prose paragraph or a
// fenced code block.
type Block struct {
	Code bool
	Text string
	// Spans is Text cut into its inline styles, and nil for a code block or a
	// paragraph without markup. A list item starts with a Bullet span.
	Spans []InlineSpan
	// Lang is the language a code block's fence names, such as "asm" or "c".
	// It lets tests find the examples that an assembler should accept.
	Lang string
}
