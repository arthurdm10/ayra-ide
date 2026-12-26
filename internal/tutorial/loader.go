package tutorial

import (
	"bytes"
	"cmp"
	"embed"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"
)

//go:embed all:builtin
var builtinFS embed.FS

// LoadEmbedded reads and validates all embedded tutorial packs and their
// lessons in pack.json order.
func LoadEmbedded() ([]Pack, []Lesson, error) {
	return load(builtinFS)
}

func load(fsys fs.FS) ([]Pack, []Lesson, error) {
	entries, err := fs.ReadDir(fsys, "builtin")
	if err != nil {
		return nil, nil, fmt.Errorf("builtin: read directory: %w", err)
	}
	var packs []Pack
	var lessons []Lesson
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		packDir := path.Join("builtin", e.Name())
		packPath := path.Join(packDir, "pack.json")
		p, err := loadPack(fsys, packPath)
		if err != nil {
			return nil, nil, err
		}
		packs = append(packs, p)
		for _, lessonDirName := range p.Lessons {
			if !isCleanRelative(lessonDirName) {
				return nil, nil, fmt.Errorf("%s: lessons: invalid relative path %q", packPath, lessonDirName)
			}
			l, err := loadLesson(fsys, p, lessonDirName, path.Join(packDir, lessonDirName))
			if err != nil {
				return nil, nil, err
			}
			lessons = append(lessons, l)
		}
	}
	return packs, lessons, nil
}

func loadPack(fsys fs.FS, packPath string) (Pack, error) {
	data, err := fs.ReadFile(fsys, packPath)
	if err != nil {
		return Pack{}, fmt.Errorf("%s: %w", packPath, err)
	}
	var p Pack
	if err := json.Unmarshal(data, &p, json.RejectUnknownMembers(true)); err != nil {
		return Pack{}, fmt.Errorf("%s: %w", packPath, err)
	}
	if p.SchemaVersion != 1 {
		return Pack{}, fmt.Errorf("%s: schema_version: got %d, want 1", packPath, p.SchemaVersion)
	}
	if strings.TrimSpace(p.ID) == "" {
		return Pack{}, fmt.Errorf("%s: id: must not be empty", packPath)
	}
	if strings.TrimSpace(p.Title) == "" {
		return Pack{}, fmt.Errorf("%s: title: must not be empty", packPath)
	}
	if len(p.Lessons) == 0 {
		return Pack{}, fmt.Errorf("%s: lessons: must not be empty", packPath)
	}
	return p, strayBraces(packPath, p)
}

// strayBraces rejects double braces in any string of v as JSON holds it. By
// the time the loader asks, it has rendered every text that takes a marker,
// so what is left would reach the screen, or a check, as typed.
func strayBraces(file string, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("%s: %w", file, err)
	}
	dec := jsontext.NewDecoder(bytes.NewReader(data))
	for {
		tok, err := dec.ReadToken()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("%s: %w", file, err)
		}
		if tok.Kind() != '"' {
			continue
		}
		if s := tok.String(); strings.Contains(s, "{{") || strings.Contains(s, "}}") {
			return fmt.Errorf("%s: %s: %q takes no marker", file, dec.StackPointer(), s)
		}
	}
}

func loadLesson(fsys fs.FS, pack Pack, dirName, lessonDir string) (Lesson, error) {
	lessonPath := path.Join(lessonDir, "lesson.json")
	data, err := fs.ReadFile(fsys, lessonPath)
	if err != nil {
		return Lesson{}, fmt.Errorf("%s: %w", lessonPath, err)
	}
	var l Lesson
	if err := json.Unmarshal(data, &l, json.RejectUnknownMembers(true)); err != nil {
		return Lesson{}, fmt.Errorf("%s: %w", lessonPath, err)
	}
	l.PackID = pack.ID
	l.PackTitle = pack.Title
	l.Dir = dirName

	if strings.TrimSpace(l.ID) == "" {
		return Lesson{}, fmt.Errorf("%s: id: must not be empty", lessonPath)
	}
	if strings.TrimSpace(l.Title) == "" {
		return Lesson{}, fmt.Errorf("%s: title: must not be empty", lessonPath)
	}
	switch l.Difficulty {
	case "beginner", "intermediate", "advanced":
	default:
		return Lesson{}, fmt.Errorf("%s: difficulty: invalid value %q", lessonPath, l.Difficulty)
	}
	if err := validateSources(lessonPath, l.Sources); err != nil {
		return Lesson{}, err
	}
	if len(l.Steps) == 0 {
		return Lesson{}, fmt.Errorf("%s: steps: must not be empty", lessonPath)
	}

	variants, err := loadVariants(fsys, lessonPath, lessonDir)
	if err != nil {
		return Lesson{}, err
	}
	l.Variants = variants
	for i := range l.Variants {
		v := &l.Variants[i]
		v.Sources = slices.DeleteFunc(slices.Clone(l.Sources), func(s Source) bool {
			return s.Syntax != "" && s.Syntax != v.Syntax
		})
		if len(v.Sources) == 0 {
			return Lesson{}, fmt.Errorf("%s: sources: none for %s", lessonPath, v.Syntax)
		}
		if err := requireLicenseFile(lessonPath, l.Variants[0], *v); err != nil {
			return Lesson{}, err
		}
		if v.Steps, err = loadSteps(fsys, lessonPath, lessonDir, *v, l.Steps, fileRenamer(l.Variants[0], *v)); err != nil {
			return Lesson{}, err
		}
		shown := l
		shown.Steps, shown.Sources = v.Steps, v.Sources
		if err := strayBraces(lessonPath, shown); err != nil {
			return Lesson{}, err
		}
	}
	l.Steps, l.Sources = l.Variants[0].Steps, l.Variants[0].Sources
	return l, nil
}

// loadSteps returns a copy of steps worded for v, with their pages loaded and
// everything they refer to checked against v's files. rename gives v's names
// for the source files the text mentions.
func loadSteps(fsys fs.FS, lessonPath, lessonDir string, v Variant, steps []Step, rename func(string) string) ([]Step, error) {
	var markerErr error
	reword := func(s *string) {
		text, err := renderMarkers(*s, v.Syntax)
		if err != nil {
			markerErr = cmp.Or(markerErr, err)
			return
		}
		if strings.TrimSpace(text) == "" && strings.TrimSpace(*s) != "" {
			markerErr = cmp.Or(markerErr, fmt.Errorf("marker leaves no text for %s in %q", v.Syntax, clip(*s)))
			return
		}
		*s = rename(text)
	}
	renameAnchor := func(a *Anchor) *Anchor {
		if a == nil {
			return nil
		}
		b := *a
		b.File = rename(b.File)
		return &b
	}

	steps = slices.Clone(steps)
	seenSteps := make(map[string]bool, len(steps))
	for i := range steps {
		s := &steps[i]
		if strings.TrimSpace(s.ID) == "" {
			return nil, fmt.Errorf("%s: steps[%d].id: must not be empty", lessonPath, i)
		}
		if seenSteps[s.ID] {
			return nil, fmt.Errorf("%s: steps[%d].id: duplicate step id %q", lessonPath, i, s.ID)
		}
		seenSteps[s.ID] = true
		if !isCleanRelative(s.BodyFile) {
			return nil, fmt.Errorf("%s: steps[%d].body_file: invalid path %q", lessonPath, i, s.BodyFile)
		}
		bodyBytes, err := fs.ReadFile(fsys, path.Join(lessonDir, s.BodyFile))
		if err != nil {
			return nil, fmt.Errorf("%s: steps[%d].body_file: %w", lessonPath, i, err)
		}
		body := string(bodyBytes)
		reword(&body)
		if markerErr != nil {
			return nil, fmt.Errorf("%s: steps[%d].body_file %s: %w", lessonPath, i, s.BodyFile, markerErr)
		}
		if s.Body, err = parseBodyBlocks(body, v.Syntax); err != nil {
			return nil, fmt.Errorf("%s: steps[%d].body_file %s: %w", lessonPath, i, s.BodyFile, err)
		}
		if len(s.Body) == 0 {
			return nil, fmt.Errorf("%s: steps[%d].body_file %s: nothing to show for %s", lessonPath, i, s.BodyFile, v.Syntax)
		}
		reword(&s.Title)
		s.Hints = slices.Clone(s.Hints)
		for j := range s.Hints {
			reword(&s.Hints[j])
		}

		switch s.FocusTarget {
		case "", "editor", "registers", "stack", "memory", "console", "simd", "watch", "trace", "disasm":
		default:
			return nil, fmt.Errorf("%s: steps[%d].focus_target: invalid value %q", lessonPath, i, s.FocusTarget)
		}

		if s.OpenFile != "" {
			s.OpenFile = rename(s.OpenFile)
			if _, ok := v.Files[s.OpenFile]; !ok || !isCleanRelative(s.OpenFile) {
				return nil, fmt.Errorf("%s: steps[%d].open_file: %q is not a file of %s/%s", lessonPath, i, s.OpenFile, lessonDir, v.Syntax)
			}
		}

		s.Highlights = slices.Clone(s.Highlights)
		for j := range s.Highlights {
			a := &s.Highlights[j]
			a.File = rename(a.File)
			if err := validateAnchor(lessonPath, lessonDir, v, fmt.Sprintf("steps[%d].highlights[%d]", i, j), *a); err != nil {
				return nil, err
			}
		}

		s.Objectives = slices.Clone(s.Objectives)
		seenObjs := make(map[string]bool, len(s.Objectives))
		for j := range s.Objectives {
			o := &s.Objectives[j]
			if strings.TrimSpace(o.ID) == "" {
				return nil, fmt.Errorf("%s: steps[%d].objectives[%d].id: must not be empty", lessonPath, i, j)
			}
			if seenObjs[o.ID] {
				return nil, fmt.Errorf("%s: steps[%d].objectives[%d].id: duplicate objective id %q", lessonPath, i, j, o.ID)
			}
			seenObjs[o.ID] = true
			reword(&o.Label)
			c := &o.Check
			for _, text := range []*string{&c.Expr, &c.Prompt, &c.Explain} {
				reword(text)
			}
			c.Anchor, c.AskAt, c.RevealAt = renameAnchor(c.Anchor), renameAnchor(c.AskAt), renameAnchor(c.RevealAt)
			field := fmt.Sprintf("steps[%d].objectives[%d].check", i, j)
			if err := validateCheck(lessonPath, lessonDir, v, field, *c); err != nil {
				return nil, err
			}
			if c.WrongExplain != nil {
				if c.Kind != "predict" {
					return nil, fmt.Errorf("%s: %s.wrong_explain: only a predict check takes it", lessonPath, field)
				}
				// A new map: the variants share the one that was decoded.
				wrong := make(map[string]string, len(c.WrongExplain))
				for _, key := range slices.Sorted(maps.Keys(c.WrongExplain)) {
					answer, err := ParseAnswer(*c, key)
					if err != nil {
						return nil, fmt.Errorf("%s: %s.wrong_explain: key %q: %w", lessonPath, field, key, err)
					}
					if _, dup := wrong[answer]; dup {
						return nil, fmt.Errorf("%s: %s.wrong_explain: key %q repeats the answer %q", lessonPath, field, key, answer)
					}
					text := c.WrongExplain[key]
					reword(&text)
					wrong[answer] = text
				}
				c.WrongExplain = wrong
			}
		}
		if markerErr != nil {
			return nil, fmt.Errorf("%s: steps[%d]: %w", lessonPath, i, markerErr)
		}
	}
	return steps, nil
}

func validateSources(lessonPath string, sources []Source) error {
	if len(sources) == 0 {
		return fmt.Errorf("%s: sources: must have at least one source", lessonPath)
	}
	for i, src := range sources {
		if strings.TrimSpace(src.Title) == "" {
			return fmt.Errorf("%s: sources[%d].title: must not be empty", lessonPath, i)
		}
		if strings.TrimSpace(src.Author) == "" {
			return fmt.Errorf("%s: sources[%d].author: must not be empty", lessonPath, i)
		}
		if !strings.HasPrefix(src.URL, "https://") {
			return fmt.Errorf("%s: sources[%d].url: must start with https:// (got %q)", lessonPath, i, src.URL)
		}
		if src.Archived != "" && !strings.HasPrefix(src.Archived, "https://") {
			return fmt.Errorf("%s: sources[%d].archived: must start with https:// (got %q)", lessonPath, i, src.Archived)
		}
		if strings.TrimSpace(src.License) == "" {
			return fmt.Errorf("%s: sources[%d].license: must not be empty", lessonPath, i)
		}
		if _, err := time.Parse(time.DateOnly, src.Accessed); err != nil {
			return fmt.Errorf("%s: sources[%d].accessed: invalid date %q (want YYYY-MM-DD)", lessonPath, i, src.Accessed)
		}
		if strings.TrimSpace(src.UsedFor) == "" {
			return fmt.Errorf("%s: sources[%d].used_for: must not be empty", lessonPath, i)
		}
		switch src.Syntax {
		case "", "gas", "nasm":
		default:
			return fmt.Errorf("%s: sources[%d].syntax: invalid value %q", lessonPath, i, src.Syntax)
		}
		if src.Adapted && strings.Contains(strings.ToLower(src.License), "all rights reserved") {
			return fmt.Errorf("%s: sources[%d].adapted: cannot adapt source with %q license", lessonPath, i, src.License)
		}
	}
	return nil
}

// requireLicenseFile checks that a variant adapted from someone else's work
// carries that work's notice in its folder, which is what the learner receives
// a copy of. A notice that v shares with first does not cover a source only v
// has.
func requireLicenseFile(lessonPath string, first, v Variant) error {
	var found, own bool
	for name, data := range v.Files {
		if strings.Contains(name, "/") || !strings.HasSuffix(name, "-LICENSE.txt") {
			continue
		}
		found = true
		own = own || v.Syntax == first.Syntax || !bytes.Equal(data, first.Files[name])
	}
	for _, s := range v.Sources {
		if s.Adapted && (!found || s.Syntax != "" && !own) {
			return fmt.Errorf("%s: adapted source %q needs its notice in %s/*-LICENSE.txt", lessonPath, s.Title, v.Syntax)
		}
	}
	return nil
}

func loadVariants(fsys fs.FS, lessonPath, lessonDir string) ([]Variant, error) {
	var variants []Variant
	for _, syntax := range []string{"gas", "nasm"} {
		vDir := path.Join(lessonDir, syntax)
		if info, err := fs.Stat(fsys, vDir); err != nil || !info.IsDir() {
			continue
		}
		v := Variant{
			Syntax:   syntax,
			Files:    make(map[string][]byte),
			Solution: make(map[string][]byte),
		}
		err := fs.WalkDir(fsys, vDir, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			rel := strings.TrimPrefix(p, vDir+"/")
			if !isCleanRelative(rel) {
				return fmt.Errorf("%s: invalid variant file path %q", p, rel)
			}
			data, readErr := fs.ReadFile(fsys, p)
			if readErr != nil {
				return fmt.Errorf("%s: %w", p, readErr)
			}
			if solRel, isSol := strings.CutPrefix(rel, "solution/"); isSol {
				v.Solution[solRel] = data
				return nil
			}
			v.Files[rel] = data
			return nil
		})
		if err != nil {
			return nil, err
		}
		// Test cases, data and notices are the same in every syntax, so a later
		// variant holds only what differs and takes the rest from the first.
		if len(variants) > 0 {
			for name, data := range variants[0].Files {
				if _, own := v.Files[name]; !own && name != ".ayra.json" && path.Ext(name) != ".s" {
					v.Files[name] = data
				}
			}
		}
		projBytes, ok := v.Files[".ayra.json"]
		if !ok {
			return nil, fmt.Errorf("%s: missing %s/.ayra.json", lessonPath, syntax)
		}
		var proj struct {
			Assembler string `json:"assembler"`
			EntryFile string `json:"entry_file"`
		}
		if err := json.Unmarshal(projBytes, &proj); err != nil {
			return nil, fmt.Errorf("%s/.ayra.json: %w", path.Join(lessonDir, syntax), err)
		}
		if !isCleanRelative(proj.EntryFile) {
			return nil, fmt.Errorf("%s/.ayra.json: entry_file: invalid path %q", path.Join(lessonDir, syntax), proj.EntryFile)
		}
		if _, exists := v.Files[proj.EntryFile]; !exists {
			return nil, fmt.Errorf("%s/.ayra.json: entry_file: %q not found", path.Join(lessonDir, syntax), proj.EntryFile)
		}
		v.EntryFile = proj.EntryFile
		variants = append(variants, v)
	}
	if len(variants) == 0 {
		return nil, fmt.Errorf("%s: variant: lesson must have at least one gas or nasm directory", lessonPath)
	}
	return variants, nil
}

var (
	// floatExpr matches an expression that reads a float instead of its bits,
	// such as $xmm0.v2_double[0], *(double*)&x or $st0. The debugger returns
	// integers, so its fraction would be lost.
	floatExpr = regexp.MustCompile(`\b(v\d+_)?(float|double)\b|\b_Float\d+|\$st[0-7]?\b`)
	// addressExpr matches a symbol on its own, with or without &. The debugger
	// returns its address, not what is stored there.
	addressExpr = regexp.MustCompile(`^\s*&?\s*([A-Za-z_.][\w.$]*)\s*$`)
)

func validateCheck(lessonPath, lessonDir string, v Variant, field string, c Check) error {
	if c.InLabel != "" && c.Kind != "source_uses" {
		return fmt.Errorf("%s: %s.in_label: only a source_uses check takes it", lessonPath, field)
	}
	if c.Tolerance != 0 && (c.Kind != "predict" || c.Answer != "float") {
		return fmt.Errorf("%s: %s.tolerance: only a predict check with answer \"float\" takes it", lessonPath, field)
	}
	// JSON has no NaN or infinity, and the decoder rejects a number too large.
	if c.Tolerance < 0 {
		return fmt.Errorf("%s: %s.tolerance: must not be negative", lessonPath, field)
	}
	switch c.Kind {
	case "builds", "tests_pass":
		return nil
	case "source_uses":
		if strings.TrimSpace(c.Mnemonic) == "" {
			return fmt.Errorf("%s: %s.mnemonic: must not be empty", lessonPath, field)
		}
		if c.InLabel == "" {
			return nil
		}
		// The learner may have to write the function, so the solution is what
		// must have it. Only the entry file is searched when the check runs.
		file, src := v.EntryFile, v.Files[v.EntryFile]
		if sol, ok := v.Solution[v.EntryFile]; ok {
			file, src = "solution/"+v.EntryFile, sol
		}
		if _, _, ok := functionBody(v.EntryFile, string(src), c.InLabel, v.Syntax); !ok {
			return fmt.Errorf("%s: %s.in_label: no label %q in %s/%s/%s (local and numeric labels do not count)", lessonPath, field, c.InLabel, lessonDir, v.Syntax, file)
		}
		return nil
	case "breakpoint_at", "stopped_at":
		if c.Anchor == nil {
			return fmt.Errorf("%s: %s.anchor: required for %s", lessonPath, field, c.Kind)
		}
		return validateAnchor(lessonPath, lessonDir, v, field+".anchor", *c.Anchor)
	case "stopped_expr":
		if strings.TrimSpace(c.Expr) == "" {
			return fmt.Errorf("%s: %s.expr: must not be empty", lessonPath, field)
		}
		if c.Anchor != nil {
			return validateAnchor(lessonPath, lessonDir, v, field+".anchor", *c.Anchor)
		}
		return nil
	case "predict":
		if c.AskAt == nil {
			return fmt.Errorf("%s: %s.ask_at: required for predict", lessonPath, field)
		}
		if strings.TrimSpace(c.Prompt) == "" {
			return fmt.Errorf("%s: %s.prompt: must not be empty", lessonPath, field)
		}
		switch c.Answer {
		case "value", "uint", "float":
			if strings.TrimSpace(c.Expr) == "" {
				return fmt.Errorf("%s: %s.expr: required when answer is %q", lessonPath, field, c.Answer)
			}
			if m := addressExpr.FindStringSubmatch(c.Expr); m != nil && c.Answer == "float" {
				return fmt.Errorf("%s: %s.expr: %q is an address; to read the double stored there use *(long*)&%s", lessonPath, field, c.Expr, m[1])
			}
			if c.Answer == "float" && floatExpr.MatchString(c.Expr) {
				return fmt.Errorf("%s: %s.expr: %q must read the bits of the double as an integer, as in $xmm0.v2_int64[0] or *(long*)&total", lessonPath, field, c.Expr)
			}
		case "branch":
		default:
			return fmt.Errorf("%s: %s.answer: invalid value %q (want \"value\", \"uint\", \"float\" or \"branch\")", lessonPath, field, c.Answer)
		}
		if err := validateAnchor(lessonPath, lessonDir, v, field+".ask_at", *c.AskAt); err != nil {
			return err
		}
		if c.RevealAt != nil {
			if err := validateAnchor(lessonPath, lessonDir, v, field+".reveal_at", *c.RevealAt); err != nil {
				return err
			}
		}
		return nil
	default:
		return fmt.Errorf("%s: %s.kind: unknown check kind %q", lessonPath, field, c.Kind)
	}
}

func validateAnchor(lessonPath, lessonDir string, v Variant, field string, a Anchor) error {
	if a.Marker == "" && a.Label == "" && a.Line <= 0 {
		return fmt.Errorf("%s: %s: anchor must set marker, label, or line", lessonPath, field)
	}
	if a.File != "" && (!isCleanRelative(a.File) || strings.ContainsAny(a.File, "{}")) {
		return fmt.Errorf("%s: %s.file: invalid path %q", lessonPath, field, a.File)
	}
	desc := cmp.Or(a.Marker, a.Label, fmt.Sprintf("line %d", a.Line))
	file := cmp.Or(a.File, v.EntryFile)
	starter, ok := v.Files[file]
	if !ok {
		return fmt.Errorf("%s: %s: file %q missing in %s/%s", lessonPath, field, file, lessonDir, v.Syntax)
	}
	if _, found := resolveExplicit(a, file, string(starter), v.Syntax); !found {
		return fmt.Errorf("%s: %s: %s not found in %s/%s/%s", lessonPath, field, desc, lessonDir, v.Syntax, file)
	}
	solBytes, hasSol := v.Solution[file]
	if !hasSol {
		solBytes = starter
	}
	if _, found := resolveExplicit(a, file, string(solBytes), v.Syntax); !found {
		solName := file
		if hasSol {
			solName = "solution/" + file
		}
		return fmt.Errorf("%s: %s: %s not found in %s/%s/%s", lessonPath, field, desc, lessonDir, v.Syntax, solName)
	}
	return nil
}

func isCleanRelative(p string) bool {
	if p == "" || strings.ContainsRune(p, 0) || strings.HasPrefix(p, "/") || strings.Contains(p, "\\") {
		return false
	}
	if path.Clean(p) != p || p == "." || p == ".." || strings.HasPrefix(p, "../") {
		return false
	}
	return true
}

// parseBodyBlocks splits a page into paragraphs, list items and code blocks
// as syntax reads it. A line starting "- " is an item, which indented lines
// continue. A code block that differs between syntaxes is written twice: a
// fence tagged gas directly followed by one tagged nasm in the same language.
// Only the one for syntax is kept, and an empty one leaves no block. A tagged
// fence without its partner is an error, so one syntax cannot lose an example
// unnoticed.
func parseBodyBlocks(md, syntax string) ([]Block, error) {
	type taggedBlock struct {
		Block
		tag string
	}
	var blocks []taggedBlock
	var para, code []string
	var lang, tag, open string
	inCode, inItem := false, false

	flushPara := func() {
		if len(para) == 0 {
			return
		}
		b := Block{Text: strings.Join(para, " ")}
		b.Spans = parseInline(b.Text)
		if inItem {
			if b.Spans == nil {
				b.Spans = []InlineSpan{{Text: b.Text}}
			}
			b.Spans = slices.Insert(b.Spans, 0, InlineSpan{Text: "• ", Bullet: true})
		}
		if b.Spans != nil {
			var plain strings.Builder
			for _, span := range b.Spans {
				plain.WriteString(span.Text)
			}
			b.Text = plain.String()
		}
		blocks = append(blocks, taggedBlock{Block: b})
		para, inItem = nil, false
	}
	flushCode := func() {
		blocks = append(blocks, taggedBlock{Block: Block{Code: true, Lang: lang, Text: strings.Join(code, "\n")}, tag: tag})
		code = nil
	}

	for raw := range strings.SplitSeq(strings.ReplaceAll(md, "\r\n", "\n"), "\n") {
		trimmed := strings.TrimSpace(raw)
		if info, isFence := strings.CutPrefix(trimmed, "```"); isFence {
			if inCode {
				if info != "" {
					return nil, fmt.Errorf("fence %q is not closed before fence %q", open, info)
				}
				flushCode()
				inCode = false
				continue
			}
			flushPara()
			inCode = true
			lang, tag, open = "", "", info
			words := strings.Fields(info)
			if len(words) > 0 {
				lang = words[0]
			}
			if len(words) > 1 {
				tag = words[1]
			}
			if len(words) > 2 {
				return nil, fmt.Errorf("fence %q: unexpected word %q", info, words[2])
			}
			// A mistyped language would hide an example from the test that
			// assembles them, and a syntax in its place would show the block to
			// both syntaxes.
			switch lang {
			case "asm", "att", "c", "sh", "text":
			default:
				return nil, fmt.Errorf("fence %q: unknown language %q (want asm, att, c, sh or text, then any gas or nasm tag)", info, lang)
			}
			if tag != "" && tag != "gas" && tag != "nasm" {
				return nil, fmt.Errorf("fence %q: unknown tag %q (want gas or nasm)", info, tag)
			}
			continue
		}
		if inCode {
			code = append(code, raw)
			continue
		}
		// A lone "-" is an item whose text belongs to the other syntax.
		if trimmed == "" || trimmed == "-" {
			flushPara()
			continue
		}
		if item, ok := strings.CutPrefix(trimmed, "- "); ok {
			flushPara()
			inItem = true
			trimmed = strings.TrimSpace(item)
		} else if inItem && raw[0] != ' ' && raw[0] != '\t' {
			flushPara()
		}
		para = append(para, trimmed)
	}
	if inCode {
		return nil, fmt.Errorf("fence %q is not closed", open)
	}
	flushPara()

	var out []Block
	for i, b := range blocks {
		empty := b.Code && strings.TrimSpace(b.Text) == ""
		switch b.tag {
		case "":
			if empty {
				return nil, fmt.Errorf("block %d of the page: the %s fence is empty", i+1, b.Lang)
			}
		case "gas":
			if i+1 == len(blocks) || blocks[i+1].tag != "nasm" {
				return nil, fmt.Errorf("block %d of the page: the %s fence tagged gas needs one tagged nasm directly after it, near %q", i+1, b.Lang, clip(b.Text))
			}
			next := blocks[i+1]
			if next.Lang != b.Lang {
				return nil, fmt.Errorf("block %d of the page: the fences tagged gas and nasm differ in language: %s and %s, near %q", i+1, b.Lang, next.Lang, clip(b.Text))
			}
			if empty && strings.TrimSpace(next.Text) == "" {
				return nil, fmt.Errorf("block %d of the page: the fences tagged gas and nasm are both empty", i+1)
			}
		case "nasm":
			if i == 0 || blocks[i-1].tag != "gas" {
				return nil, fmt.Errorf("block %d of the page: the %s fence tagged nasm needs one tagged gas directly before it, near %q", i+1, b.Lang, clip(b.Text))
			}
		}
		if !empty && (b.tag == "" || b.tag == syntax) {
			out = append(out, b.Block)
		}
	}
	return slices.Clip(out), nil
}
