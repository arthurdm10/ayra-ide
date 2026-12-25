package tutorial

import (
	"cmp"
	"embed"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"path"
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
	return p, nil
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
	// Nothing renders the title or the summary, so a marker there would reach
	// the screen as typed.
	for _, f := range [][2]string{{"title", l.Title}, {"summary", l.Summary}} {
		if strings.Contains(f[1], "{{") || strings.Contains(f[1], "}}") {
			return Lesson{}, fmt.Errorf("%s: %s: has one wording for every syntax, so it takes no marker", lessonPath, f[0])
		}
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
	if err := requireLicenseFiles(lessonPath, l); err != nil {
		return Lesson{}, err
	}

	for i := range l.Variants {
		v := &l.Variants[i]
		text, err := loadVariantText(fsys, path.Join(lessonDir, v.Syntax+".json"))
		if err != nil {
			return Lesson{}, err
		}
		own := slices.DeleteFunc(slices.Clone(l.Sources), func(s Source) bool {
			return s.Syntax != "" && s.Syntax != v.Syntax
		})
		v.Sources = slices.Concat(own, text.Sources)
		if v.Steps, err = loadSteps(fsys, lessonPath, lessonDir, *v, l.Steps, fileRenamer(l.Variants[0], *v), text.Replace); err != nil {
			return Lesson{}, err
		}
	}
	l.Steps, l.Sources = l.Variants[0].Steps, l.Variants[0].Sources
	return l, nil
}

func loadVariantText(fsys fs.FS, textPath string) (variantText, error) {
	var text variantText
	data, err := fs.ReadFile(fsys, textPath)
	if errors.Is(err, fs.ErrNotExist) {
		return text, nil
	}
	if err != nil {
		return text, fmt.Errorf("%s: %w", textPath, err)
	}
	if err := json.Unmarshal(data, &text, json.RejectUnknownMembers(true)); err != nil {
		return text, fmt.Errorf("%s: %w", textPath, err)
	}
	if len(text.Sources) > 0 {
		if err := validateSources(textPath, text.Sources); err != nil {
			return text, err
		}
	}
	return text, nil
}

// loadSteps returns a copy of steps worded for v, with their pages loaded and
// everything they refer to checked against v's files. rename gives v's names
// for the source files the text mentions.
func loadSteps(fsys fs.FS, lessonPath, lessonDir string, v Variant, steps []Step, rename func(string) string, replace [][2]string) ([]Step, error) {
	used := make([]bool, len(replace))
	var markerErr error
	reword := func(s *string) {
		text, err := renderMarkers(*s, v.Syntax)
		if err != nil {
			markerErr = cmp.Or(markerErr, err)
			return
		}
		for i, r := range replace {
			if r[0] != "" && strings.Contains(text, r[0]) {
				used[i] = true
				text = strings.ReplaceAll(text, r[0], r[1])
			}
		}
		*s = rename(text)
	}
	rewordAnchor := func(a *Anchor) *Anchor {
		if a == nil {
			return nil
		}
		b := *a
		reword(&b.File)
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
			return nil, fmt.Errorf("%s: steps[%d]: %w", lessonPath, i, markerErr)
		}
		if s.Body, err = parseBodyBlocks(body, v.Syntax); err != nil {
			return nil, fmt.Errorf("%s: steps[%d].body_file: %w", lessonPath, i, err)
		}
		reword(&s.Title)
		s.Hints = slices.Clone(s.Hints)
		for j := range s.Hints {
			reword(&s.Hints[j])
		}

		switch s.FocusTarget {
		case "", "editor", "registers", "stack", "memory", "console":
		default:
			return nil, fmt.Errorf("%s: steps[%d].focus_target: invalid value %q", lessonPath, i, s.FocusTarget)
		}

		s.Highlights = slices.Clone(s.Highlights)
		for j := range s.Highlights {
			a := &s.Highlights[j]
			reword(&a.File)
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
			c.Anchor, c.AskAt, c.RevealAt = rewordAnchor(c.Anchor), rewordAnchor(c.AskAt), rewordAnchor(c.RevealAt)
			if err := validateCheck(lessonPath, lessonDir, v, fmt.Sprintf("steps[%d].objectives[%d].check", i, j), *c); err != nil {
				return nil, err
			}
		}
		if markerErr != nil {
			return nil, fmt.Errorf("%s: steps[%d]: %w", lessonPath, i, markerErr)
		}
	}
	if i := slices.Index(used, false); i >= 0 {
		return nil, fmt.Errorf("%s: replace[%d]: %q is not in the lesson", path.Join(lessonDir, v.Syntax+".json"), i, replace[i][0])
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

// requireLicenseFiles checks that a lesson adapted from someone else's work
// carries that work's notice in every variant folder, which is what the
// learner receives a copy of.
func requireLicenseFiles(lessonPath string, l Lesson) error {
	if !slices.ContainsFunc(l.Sources, func(s Source) bool { return s.Adapted }) {
		return nil
	}
	for _, v := range l.Variants {
		found := false
		for name := range v.Files {
			found = found || !strings.Contains(name, "/") && strings.HasSuffix(name, "-LICENSE.txt")
		}
		if !found {
			return fmt.Errorf("%s: an adapted source needs its notice in %s/*-LICENSE.txt", lessonPath, v.Syntax)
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
				if _, own := v.Files[name]; !own && name != ".asmide.json" && path.Ext(name) != ".s" {
					v.Files[name] = data
				}
			}
		}
		projBytes, ok := v.Files[".asmide.json"]
		if !ok {
			return nil, fmt.Errorf("%s: missing %s/.asmide.json", lessonPath, syntax)
		}
		var proj struct {
			Assembler string `json:"assembler"`
			EntryFile string `json:"entry_file"`
		}
		if err := json.Unmarshal(projBytes, &proj); err != nil {
			return nil, fmt.Errorf("%s/.asmide.json: %w", path.Join(lessonDir, syntax), err)
		}
		if !isCleanRelative(proj.EntryFile) {
			return nil, fmt.Errorf("%s/.asmide.json: entry_file: invalid path %q", path.Join(lessonDir, syntax), proj.EntryFile)
		}
		if _, exists := v.Files[proj.EntryFile]; !exists {
			return nil, fmt.Errorf("%s/.asmide.json: entry_file: %q not found", path.Join(lessonDir, syntax), proj.EntryFile)
		}
		v.EntryFile = proj.EntryFile
		variants = append(variants, v)
	}
	if len(variants) == 0 {
		return nil, fmt.Errorf("%s: variant: lesson must have at least one gas or nasm directory", lessonPath)
	}
	return variants, nil
}

func validateCheck(lessonPath, lessonDir string, v Variant, field string, c Check) error {
	switch c.Kind {
	case "builds", "tests_pass":
		return nil
	case "source_uses":
		if strings.TrimSpace(c.Mnemonic) == "" {
			return fmt.Errorf("%s: %s.mnemonic: must not be empty", lessonPath, field)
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
		case "value":
			if strings.TrimSpace(c.Expr) == "" {
				return fmt.Errorf("%s: %s.expr: required when answer is \"value\"", lessonPath, field)
			}
		case "branch":
		default:
			return fmt.Errorf("%s: %s.answer: invalid value %q (want \"value\" or \"branch\")", lessonPath, field, c.Answer)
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
	if a.File != "" && !isCleanRelative(a.File) {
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

// parseBodyBlocks splits a page into paragraphs and code blocks as syntax
// reads it. A code block that differs between syntaxes is written twice: a
// fence tagged gas directly followed by one tagged nasm in the same language.
// Only the one for syntax is kept. A tagged fence without its partner is an
// error, so one syntax cannot lose an example unnoticed.
func parseBodyBlocks(md, syntax string) ([]Block, error) {
	type taggedBlock struct {
		Block
		tag string
	}
	var blocks []taggedBlock
	var para, code []string
	var lang, tag string
	inCode := false

	flushPara := func() {
		if len(para) == 0 {
			return
		}
		blocks = append(blocks, taggedBlock{Block: Block{Text: strings.Join(para, " ")}})
		para = nil
	}
	flushCode := func() {
		blocks = append(blocks, taggedBlock{Block: Block{Code: true, Lang: lang, Text: strings.Join(code, "\n")}, tag: tag})
		code = nil
	}

	for raw := range strings.SplitSeq(strings.ReplaceAll(md, "\r\n", "\n"), "\n") {
		trimmed := strings.TrimSpace(raw)
		if info, isFence := strings.CutPrefix(trimmed, "```"); isFence {
			if inCode {
				flushCode()
				inCode = false
				continue
			}
			flushPara()
			inCode = true
			lang, tag = "", ""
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
			if tag != "" && tag != "gas" && tag != "nasm" {
				return nil, fmt.Errorf("fence %q: unknown tag %q (want gas or nasm)", info, tag)
			}
			continue
		}
		if inCode {
			code = append(code, raw)
			continue
		}
		if trimmed == "" {
			flushPara()
			continue
		}
		para = append(para, trimmed)
	}
	if inCode {
		flushCode()
	}
	flushPara()

	var out []Block
	for i, b := range blocks {
		switch b.tag {
		case "gas":
			if i+1 == len(blocks) || blocks[i+1].tag != "nasm" {
				return nil, fmt.Errorf("the %s fence tagged gas needs one tagged nasm directly after it", b.Lang)
			}
			if next := blocks[i+1]; next.Lang != b.Lang {
				return nil, fmt.Errorf("the fences tagged gas and nasm differ in language: %s and %s", b.Lang, next.Lang)
			}
		case "nasm":
			if i == 0 || blocks[i-1].tag != "gas" {
				return nil, fmt.Errorf("the %s fence tagged nasm needs one tagged gas directly before it", b.Lang)
			}
		}
		if b.tag == "" || b.tag == syntax {
			out = append(out, b.Block)
		}
	}
	return slices.Clip(out), nil
}
