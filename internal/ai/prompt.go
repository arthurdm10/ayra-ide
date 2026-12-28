package ai

import (
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/arthurdm10/ayra-ide/internal/lang"
)

const (
	// MaxSourceLines is the most selected lines one request may carry, so a
	// prompt stays small enough to read in the preview before sending it.
	MaxSourceLines = 100
	// MaxSourceBytes bounds the same selection when its lines are long.
	MaxSourceBytes = 8 << 10
)

// SystemPrompt is the fixed instruction sent with every request. The preview
// shows it verbatim, so the user sees everything the model is told.
const SystemPrompt = `You explain x86-64 assembly to a learner inside an IDE. Explain only the code shown, line by line, in plain language.
Rules:
- Use the stated assembler and syntax. Never swap the operand order.
- The instruction reference and the debugger state come from the IDE and are correct. Where your memory disagrees with them, they win.
- State register and flag values only from the debugger state. If the program is not paused, state no runtime value.
- Put instruction mnemonics and assembly code in backticks, and nothing else.
- If you are not sure, say so. Do not invent instructions.
- Answer in plain text, at most 200 words. No headings, no tables.`

// Caps on the instruction reference, which would otherwise outgrow the code it
// describes.
const (
	promptMaxRefs  = 24
	promptMaxForms = 4
)

// promptMaxInsn bounds the bytes HoverAt gets for one instruction. It analyzes
// all its text, so the whole source would make the prompt's cost quadratic.
const promptMaxInsn = 256

// Grounding is what the IDE knows about the code to explain.
type Grounding struct {
	Assembler string // "gas" or "nasm"
	Syntax    lang.SyntaxFlavor
	File      string // tab title
	FirstLine int    // 1-based line of Source's first line
	Source    string // whole lines, no trailing newline
	State     []byte // compact JSON of the paused state; nil when not paused
}

// BuildPrompt returns the user message: everything the model is told about the code.
func BuildPrompt(g Grounding) string {
	assembler, syntax := "GAS", "Intel syntax (destination operand first)"
	if g.Assembler == "nasm" {
		assembler = "NASM"
	}
	if g.Syntax == lang.SyntaxATT {
		syntax = "AT&T syntax (source operand first; % registers, $ immediates)"
	}
	lines := fmt.Sprintf("line %d", g.FirstLine)
	if n := strings.Count(g.Source, "\n"); n > 0 {
		lines = fmt.Sprintf("lines %d-%d", g.FirstLine, g.FirstLine+n)
	}

	// Longer than any backtick run in the source, so it cannot close early.
	fence := "```"
	for strings.Contains(g.Source, fence) {
		fence += "`"
	}

	parts := []string{
		fmt.Sprintf("Assembler: %s, %s", assembler, syntax),
		fmt.Sprintf("File: %s, %s", g.File, lines),
		fence + "asm\n" + g.Source + "\n" + fence,
	}
	if refs := promptReference(g); refs != "" {
		parts = append(parts, "Instruction reference (from the IDE's instruction table; treat it as ground truth):\n"+refs)
	}
	state := "Debugger state: the program is not paused, so no register or flag values are known."
	if g.State != nil {
		state = "Debugger state (the program is paused; JSON, values in hex):\n" + string(g.State)
	}
	return strings.Join(append(parts, state), "\n\n")
}

// promptReference lists the IDE's own summary of each instruction in the source,
// never its DocURL or anything behind it.
func promptReference(g Grounding) string {
	var refs, seen []string
	runes := []rune(g.Source)
	for _, tok := range lang.TokenizeX86(g.Source, g.Assembler) {
		if tok.Kind != lang.TokenMnemonic && tok.Kind != lang.TokenUnusualMnemonic {
			continue
		}
		doc, ok := lang.HoverAt(promptInsnText(runes[tok.Start:]), 0, g.Syntax, g.Assembler, nil, nil)
		if !ok || slices.Contains(seen, doc.Title) {
			continue
		}
		seen = append(seen, doc.Title)
		ref := fmt.Sprintf("- %s: %s Forms: %s. Flags: %s.", doc.Title, doc.Summary,
			strings.Join(doc.Forms[:min(len(doc.Forms), promptMaxForms)], " | "), doc.Flags)
		// The other badges are what the editor highlights, not requirements.
		needs := slices.DeleteFunc(doc.Badges, func(b string) bool { return b == "UNUSUAL" || b == "CHANGED" })
		if len(needs) > 0 {
			ref += " Requires: " + strings.Join(needs, ", ") + "."
		}
		if refs = append(refs, ref); len(refs) == promptMaxRefs {
			break
		}
	}
	return strings.Join(refs, "\n")
}

// promptInsnText returns the start of src up to the end of its line, at most
// promptMaxInsn bytes: a mnemonic with the operands that can decide its meaning.
func promptInsnText(src []rune) string {
	text, _, _ := strings.Cut(string(src[:min(len(src), promptMaxInsn)]), "\n")
	for len(text) > promptMaxInsn {
		_, size := utf8.DecodeLastRuneInString(text)
		text = text[:len(text)-size]
	}
	return text
}
