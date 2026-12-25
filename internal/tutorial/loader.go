package tutorial

import (
	"cmp"
	"embed"
	json "encoding/json/v2"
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

	seenSteps := make(map[string]bool, len(l.Steps))
	for i := range l.Steps {
		s := &l.Steps[i]
		if strings.TrimSpace(s.ID) == "" {
			return Lesson{}, fmt.Errorf("%s: steps[%d].id: must not be empty", lessonPath, i)
		}
		if seenSteps[s.ID] {
			return Lesson{}, fmt.Errorf("%s: steps[%d].id: duplicate step id %q", lessonPath, i, s.ID)
		}
		seenSteps[s.ID] = true
		if !isCleanRelative(s.BodyFile) {
			return Lesson{}, fmt.Errorf("%s: steps[%d].body_file: invalid path %q", lessonPath, i, s.BodyFile)
		}
		bodyPath := path.Join(lessonDir, s.BodyFile)
		bodyBytes, err := fs.ReadFile(fsys, bodyPath)
		if err != nil {
			return Lesson{}, fmt.Errorf("%s: steps[%d].body_file: %w", lessonPath, i, err)
		}
		s.Body = parseBodyBlocks(string(bodyBytes))

		switch s.FocusTarget {
		case "", "editor", "registers", "stack", "memory", "console":
		default:
			return Lesson{}, fmt.Errorf("%s: steps[%d].focus_target: invalid value %q", lessonPath, i, s.FocusTarget)
		}

		for j, a := range s.Highlights {
			if err := validateAnchor(lessonPath, lessonDir, variants, fmt.Sprintf("steps[%d].highlights[%d]", i, j), a); err != nil {
				return Lesson{}, err
			}
		}

		seenObjs := make(map[string]bool, len(s.Objectives))
		for j := range s.Objectives {
			o := s.Objectives[j]
			if strings.TrimSpace(o.ID) == "" {
				return Lesson{}, fmt.Errorf("%s: steps[%d].objectives[%d].id: must not be empty", lessonPath, i, j)
			}
			if seenObjs[o.ID] {
				return Lesson{}, fmt.Errorf("%s: steps[%d].objectives[%d].id: duplicate objective id %q", lessonPath, i, j, o.ID)
			}
			seenObjs[o.ID] = true
			if err := validateCheck(lessonPath, lessonDir, variants, fmt.Sprintf("steps[%d].objectives[%d].check", i, j), o.Check); err != nil {
				return Lesson{}, err
			}
		}
	}
	return l, nil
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

func validateCheck(lessonPath, lessonDir string, variants []Variant, field string, c Check) error {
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
		return validateAnchor(lessonPath, lessonDir, variants, field+".anchor", *c.Anchor)
	case "stopped_expr":
		if strings.TrimSpace(c.Expr) == "" {
			return fmt.Errorf("%s: %s.expr: must not be empty", lessonPath, field)
		}
		if c.Anchor != nil {
			return validateAnchor(lessonPath, lessonDir, variants, field+".anchor", *c.Anchor)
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
		if err := validateAnchor(lessonPath, lessonDir, variants, field+".ask_at", *c.AskAt); err != nil {
			return err
		}
		if c.RevealAt != nil {
			if err := validateAnchor(lessonPath, lessonDir, variants, field+".reveal_at", *c.RevealAt); err != nil {
				return err
			}
		}
		return nil
	default:
		return fmt.Errorf("%s: %s.kind: unknown check kind %q", lessonPath, field, c.Kind)
	}
}

func validateAnchor(lessonPath, lessonDir string, variants []Variant, field string, a Anchor) error {
	if a.Marker == "" && a.Label == "" && a.Line <= 0 {
		return fmt.Errorf("%s: %s: anchor must set marker, label, or line", lessonPath, field)
	}
	if a.File != "" && !isCleanRelative(a.File) {
		return fmt.Errorf("%s: %s.file: invalid path %q", lessonPath, field, a.File)
	}
	desc := cmp.Or(a.Marker, a.Label, fmt.Sprintf("line %d", a.Line))
	for _, v := range variants {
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

func parseBodyBlocks(md string) []Block {
	var blocks []Block
	var para []string
	var code []string
	inCode := false

	flushPara := func() {
		if len(para) == 0 {
			return
		}
		blocks = append(blocks, Block{Code: false, Text: strings.Join(para, " ")})
		para = nil
	}
	flushCode := func() {
		blocks = append(blocks, Block{Code: true, Text: strings.Join(code, "\n")})
		code = nil
	}

	for raw := range strings.SplitSeq(strings.ReplaceAll(md, "\r\n", "\n"), "\n") {
		trimmed := strings.TrimSpace(raw)
		if strings.HasPrefix(trimmed, "```") {
			if inCode {
				flushCode()
				inCode = false
			} else {
				flushPara()
				inCode = true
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
	return slices.Clip(blocks)
}
