package tutorial

import (
	"maps"
	"regexp"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLoadEmbedded(t *testing.T) {
	packs, lessons, err := LoadEmbedded()
	require.NoError(t, err, "LoadEmbedded failed")
	require.Len(t, packs, 9)
	require.Len(t, lessons, 59)
	var want, got []string
	for _, p := range packs {
		for _, dir := range p.Lessons {
			want = append(want, p.ID+"/"+dir)
		}
	}
	for _, l := range lessons {
		got = append(got, l.PackID+"/"+l.Dir)
	}
	assert.True(t, slices.Equal(got, want), "lesson order = %q, want %q", got, want)
	steps, objs := 0, 0
	for _, l := range lessons {
		steps += len(l.Steps)
		for _, s := range l.Steps {
			objs += len(s.Objectives)
		}
		if assert.Len(t, l.Variants, 2, "lesson %s needs a GAS and a NASM version", l.ID) {
			assert.Equal(t, "gas", l.Variants[0].Syntax)
			assert.Equal(t, "nasm", l.Variants[1].Syntax)
		}
		for _, v := range l.Variants {
			for p := range v.Files {
				assert.False(t, strings.HasPrefix(p, "solution/"), "lesson %s variant %s leaked solution path %q into Files", l.ID, v.Syntax, p)
				assert.NotEqual(t, "solution", p, "lesson %s variant %s leaked solution path %q into Files", l.ID, v.Syntax, p)
			}
		}
	}
	assert.Equal(t, 221, steps)
	assert.Equal(t, 237, objs, "objectives")
}

// The Learn panel shows 32 columns of code at the default window size and font.
// A longer line wraps, and a wrapped table loses its columns.
func TestCodeBlocksFitLearnPanel(t *testing.T) {
	// Messages quoted from other programs keep their exact text.
	quoted := []string{
		"main.s:8: Error: no such instruction: `mvo rax,60'",
		"main.asm:8: error: instruction expected, found `mvo rax'",
		`callee-saved rbx changed across "call ..." at 0x...: 0x9b -> 0x28`,
	}
	_, lessons, err := LoadEmbedded()
	require.NoError(t, err)
	for _, l := range lessons {
		for _, v := range l.Variants {
			for _, s := range v.Steps {
				for _, b := range s.Body {
					if !b.Code {
						continue
					}
					for line := range strings.Lines(b.Text) {
						line = strings.TrimRight(line, "\n")
						n := len(line)
						assert.False(t, n > 32 && !slices.Contains(quoted, line), "%s/%s (%s): %d columns: %s", l.PackID, s.ID, v.Syntax, n, line)
					}
				}
			}
		}
	}
}

var (
	// gasOnly matches what only GAS reads: an address relative to rip, OFFSET,
	// ptr after a size, and a source file with the GAS extension.
	gasOnly = regexp.MustCompile(`\[rip|\bOFFSET\b|\bptr\b|(?i:ptr) \[|\b[\w-]+\.s\b`)
	// dotWord matches a word that starts with a dot, which is how GAS writes a
	// directive.
	dotWord = regexp.MustCompile(`(?:^|[^\w.])(\.[a-z_]\w*)`)
	// nasmDotWords are the dot-words NASM text may hold: section names and the
	// project file. A NASM local label such as .loop belongs here once a page
	// shows one.
	nasmDotWords = []string{".text", ".data", ".bss", ".rodata", ".ayra"}
)

// gasForms returns the pieces of text that a NASM learner could not type. It
// allows the few dot-words NASM has instead of listing GAS directives, so a
// directive nobody thought of is still found.
func gasForms(text string) []string {
	found := gasOnly.FindAllString(text, -1)
	for _, m := range dotWord.FindAllStringSubmatch(text, -1) {
		if !slices.Contains(nasmDotWords, m[1]) {
			found = append(found, m[1])
		}
	}
	return found
}

// A NASM learner should not be told to type something only GAS understands.
func TestNASMLessonsQuoteNASM(t *testing.T) {
	_, lessons, err := LoadEmbedded()
	require.NoError(t, err)
	for _, l := range lessons {
		i := slices.IndexFunc(l.Variants, func(v Variant) bool { return v.Syntax == "nasm" })
		require.GreaterOrEqual(t, i, 0, "%s has no NASM version", l.ID)
		for _, s := range l.Variants[i].Steps {
			texts := slices.Concat([]string{s.Title}, s.Hints)
			for _, b := range s.Body {
				texts = append(texts, b.Text)
			}
			for _, o := range s.Objectives {
				texts = append(texts, o.Label, o.Check.Prompt, o.Check.Explain)
			}
			for _, text := range texts {
				assert.Empty(t, gasForms(text), "%s/%s", l.PackID, s.ID)
			}
		}
	}
}

func TestGASForms(t *testing.T) {
	for in, want := range map[string][]string{
		".byte 1, 2":                {".byte"},
		"x:\n    .quad 5":           {".quad"},
		"Don't forget byte ptr.":    {"ptr"},
		"movzx eax, BYTE PTR [rdi]": {"PTR ["},
		"mov rax, [rip + x]":        {"[rip"},
		"mov rsi, OFFSET msg":       {"OFFSET"},
		"Open notes.s first.":       {"notes.s"},
		"section .data":             nil,
		"Keep .ayra.json as is.":    nil,
		"GCC writes QWORD PTR.":     nil,
		"jmp .Lloop and %.2f":       nil,
	} {
		assert.Equal(t, want, gasForms(in), in)
	}
}

func nasmPackFS() fstest.MapFS {
	fsys := minimalPackFS()
	const dir = "builtin/demo/01-hello/"
	fsys[dir+"gas/tests/ok.out"] = &fstest.MapFile{Data: []byte("ok\n")}
	fsys[dir+"nasm/.ayra.json"] = &fstest.MapFile{Data: []byte(`{"assembler":"nasm","entry_file":"main.asm"}`)}
	fsys[dir+"nasm/main.asm"] = &fstest.MapFile{Data: []byte("_start:\n  mov eax, 60 ; @here\n  syscall\n")}
	return fsys
}

func markerPackFS() fstest.MapFS {
	fsys := nasmPackFS()
	const dir = "builtin/demo/01-hello/"
	fsys[dir+"steps/01.md"] = &fstest.MapFile{Data: []byte("Open main.s. Text after a {{gas:#}}{{nasm:;}} is a comment.\n\n{{gas:}}{{nasm:Only NASM says this.}}\n\n```asm gas\nmov rax, 60 # exit\n```\n\n```asm nasm\nmov eax, 60 ; exit\n```\n")}
	fsys[dir+"lesson.json"] = &fstest.MapFile{Data: []byte(strings.NewReplacer(
		`"label": "Builds"`, `"label": "Builds with {{gas:as}}{{nasm:nasm}}"`,
		`{"marker": "@here"}`, `{"file": "main.s", "marker": "@here"}`,
	).Replace(string(minimalPackFS()[dir+"lesson.json"].Data)))}
	return fsys
}

func TestLoadRendersEachSyntax(t *testing.T) {
	_, lessons, err := load(markerPackFS())
	require.NoError(t, err)
	require.Len(t, lessons, 1)
	require.Len(t, lessons[0].Variants, 2)
	gas, nasm := lessons[0].Variants[0], lessons[0].Variants[1]

	assert.Equal(t, []Block{
		{Text: "Open main.s. Text after a # is a comment."},
		{Code: true, Lang: "asm", Text: "mov rax, 60 # exit"},
	}, gas.Steps[0].Body)
	assert.Equal(t, []Block{
		{Text: "Open main.asm. Text after a ; is a comment."},
		{Text: "Only NASM says this."},
		{Code: true, Lang: "asm", Text: "mov eax, 60 ; exit"},
	}, nasm.Steps[0].Body)
	assert.Equal(t, "Builds with as", gas.Steps[0].Objectives[0].Label)
	assert.Equal(t, "Builds with nasm", nasm.Steps[0].Objectives[0].Label)
	assert.Equal(t, "main.s", gas.Steps[0].Highlights[0].File)
	assert.Equal(t, "main.asm", nasm.Steps[0].Highlights[0].File)

	assert.Equal(t, "ok\n", string(nasm.Files["tests/ok.out"]), "test cases are shared")
	assert.NotContains(t, nasm.Files, "main.s")
	assert.Contains(t, string(nasm.Files[".ayra.json"]), "nasm")
}

func TestLoadRendersGASOnlyLesson(t *testing.T) {
	fsys := minimalPackFS()
	fsys["builtin/demo/01-hello/steps/01.md"] = &fstest.MapFile{Data: []byte("{{gas:G}}{{nasm:N}}\n\n```asm gas\nmov rax, 60\n```\n\n```asm nasm\nmov eax, 60\n```\n")}
	_, lessons, err := load(fsys)
	require.NoError(t, err)
	require.Len(t, lessons, 1)
	assert.Equal(t, []Block{{Text: "G"}, {Code: true, Lang: "asm", Text: "mov rax, 60"}}, lessons[0].Steps[0].Body)
}

func TestLoadGivesEachSyntaxItsSources(t *testing.T) {
	fsys := markerPackFS()
	const p = "builtin/demo/01-hello/lesson.json"
	fsys[p] = &fstest.MapFile{Data: []byte(strings.Replace(string(fsys[p].Data), `"sources": [`,
		`"sources": [{"title": "NASM Manual", "author": "A", "url": "https://example.com/nasm", "license": "BSD-2-Clause", "accessed": "2026-12-25", "used_for": "U", "syntax": "nasm"},`, 1))}
	_, lessons, err := load(fsys)
	require.NoError(t, err)
	require.Len(t, lessons, 1)
	require.Len(t, lessons[0].Variants, 2)
	titles := func(sources []Source) []string {
		var out []string
		for _, s := range sources {
			out = append(out, s.Title)
		}
		return out
	}
	assert.Equal(t, []string{"Ref"}, titles(lessons[0].Variants[0].Sources))
	assert.Equal(t, []string{"NASM Manual", "Ref"}, titles(lessons[0].Variants[1].Sources))
	assert.Equal(t, []string{"Ref"}, titles(lessons[0].Sources))
}

// The learner gets a copy of the variant folder, so the notice of work adapted
// for one syntax belongs in that folder. Another work's notice, which the NASM
// folder inherits from the GAS one, does not stand in for it.
func TestLoadWantsNoticeWhereSourceIsUsed(t *testing.T) {
	fsys := nasmPackFS()
	const dir = "builtin/demo/01-hello/"
	fsys[dir+"lesson.json"] = &fstest.MapFile{Data: []byte(strings.Replace(string(fsys[dir+"lesson.json"].Data), `"sources": [`,
		`"sources": [{"title": "N", "author": "A", "url": "https://example.com/nasm", "license": "MIT", "accessed": "2026-12-25", "used_for": "U", "adapted": true, "syntax": "nasm"},`, 1))}
	_, _, err := load(fsys)
	require.ErrorContains(t, err, "nasm/*-LICENSE.txt")
	fsys[dir+"gas/g-LICENSE.txt"] = &fstest.MapFile{Data: []byte("Another work\n")}
	_, _, err = load(fsys)
	require.ErrorContains(t, err, "nasm/*-LICENSE.txt")
	fsys[dir+"nasm/n-LICENSE.txt"] = &fstest.MapFile{Data: []byte("MIT\n")}
	_, _, err = load(fsys)
	assert.NoError(t, err)
}

// Two packs may be laid out next to each other in one list, so each lesson has
// to say which pack it belongs to.
func TestLoadGivesLessonsTheirPack(t *testing.T) {
	fsys := minimalPackFS()
	for p, f := range minimalPackFS() {
		fsys[strings.Replace(p, "builtin/demo/", "builtin/extra/", 1)] = f
	}
	fsys["builtin/extra/pack.json"] = &fstest.MapFile{Data: []byte(`{
		"schema_version": 1,
		"id": "extra",
		"title": "Extra",
		"lessons": ["01-hello"]
	}`)}
	_, lessons, err := load(fsys)
	require.NoError(t, err)
	require.Len(t, lessons, 2)
	for i, want := range []Pack{{ID: "demo", Title: "Demo"}, {ID: "extra", Title: "Extra"}} {
		l := lessons[i]
		assert.Equal(t, want.ID, l.PackID, "lessons[%d] pack", i)
		assert.Equal(t, want.Title, l.PackTitle, "lessons[%d] pack", i)
	}
}

func TestParseBodyBlocksPicksTaggedFence(t *testing.T) {
	const md = "Intro.\n\n```asm gas\n.quad 5 # five\n```\n\n```asm nasm\ndq 5 ; five\n```\n\n```c\nlong x;\n```\n"
	gas, err := parseBodyBlocks(md, "gas")
	require.NoError(t, err)
	nasm, err := parseBodyBlocks(md, "nasm")
	require.NoError(t, err)
	assert.Equal(t, []Block{
		{Text: "Intro."},
		{Code: true, Lang: "asm", Text: ".quad 5 # five"},
		{Code: true, Lang: "c", Text: "long x;"},
	}, gas)
	assert.Equal(t, []Block{
		{Text: "Intro."},
		{Code: true, Lang: "asm", Text: "dq 5 ; five"},
		{Code: true, Lang: "c", Text: "long x;"},
	}, nasm)
}

// An empty tagged fence gives one syntax an example the other has no use for.
func TestParseBodyBlocksDropsEmptyTaggedFence(t *testing.T) {
	const md = "```asm gas\n```\n\n```asm nasm\nalign 8, db 0\n```\n"
	gas, err := parseBodyBlocks(md, "gas")
	require.NoError(t, err)
	nasm, err := parseBodyBlocks(md, "nasm")
	require.NoError(t, err)
	assert.Empty(t, gas)
	assert.Equal(t, []Block{{Code: true, Lang: "asm", Text: "align 8, db 0"}}, nasm)
}

func TestParseBodyBlocksRejects(t *testing.T) {
	for name, tc := range map[string]struct{ md, want string }{
		"gas without nasm":     {"```asm gas\nx\n```\n", "nasm"},
		"nasm without gas":     {"```asm nasm\nx\n```\n", "gas"},
		"wrong order":          {"```asm nasm\nx\n```\n\n```asm gas\ny\n```\n", "gas"},
		"prose between":        {"```asm gas\nx\n```\n\nText.\n\n```asm nasm\ny\n```\n", "nasm"},
		"different languages":  {"```asm gas\nx\n```\n\n```text nasm\ny\n```\n", "text"},
		"unknown tag":          {"```asm att\nx\n```\n", "att"},
		"three words":          {"```asm gas extra\nx\n```\n", "extra"},
		"gas as the language":  {"```gas\nx\n```\n\n```nasm\ny\n```\n", `unknown language "gas"`},
		"nasm as the language": {"```nasm\ny\n```\n", `unknown language "nasm"`},
		"mistyped language":    {"```asn\nx\n```\n", `unknown language "asn"`},
		"no language":          {"```\nx\n```\n", `unknown language ""`},
		"empty block":          {"```asm\n\n```\n", "empty"},
		"empty pair":           {"```asm gas\n```\n\n```asm nasm\n```\n", "empty"},
		"which empty block":    {"Text.\n\n```asm gas\n```\n", "block 2"},
		"never closed":         {"```asm\nmov rax, 1\n", "not closed"},
		"opened inside":        {"```asm\nx\n\n```text\ny\n```\n", "not closed"},
		"which gas block":      {"```asm gas\nmov rax, 1\n```\n", "mov rax, 1"},
		"which nasm block":     {"```asm nasm\nmov rax, 2\n```\n", "mov rax, 2"},
		"which language pair":  {"```asm gas\nmov rax, 3\n```\n```text nasm\ny\n```\n", "mov rax, 3"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := parseBodyBlocks(tc.md, "gas")
			assert.ErrorContains(t, err, tc.want)
		})
	}
}

func minimalPackFS() fstest.MapFS {
	return fstest.MapFS{
		"builtin/demo/pack.json": &fstest.MapFile{Data: []byte(`{
			"schema_version": 1,
			"id": "demo",
			"title": "Demo",
			"lessons": ["01-hello"]
		}`)},
		"builtin/demo/01-hello/lesson.json": &fstest.MapFile{Data: []byte(`{
			"id": "hello",
			"title": "Hello",
			"summary": "Summary",
			"difficulty": "beginner",
			"steps": [
				{
					"id": "s1",
					"title": "Step 1",
					"body_file": "steps/01.md",
					"highlights": [{"marker": "@here"}],
					"objectives": [
						{"id": "o1", "label": "Builds", "check": {"kind": "builds"}}
					]
				}
			],
			"sources": [
				{
					"title": "Ref",
					"author": "Author",
					"url": "https://example.com/ref",
					"license": "MIT",
					"accessed": "2026-12-22",
					"used_for": "Background."
				}
			]
		}`)},
		"builtin/demo/01-hello/steps/01.md":         &fstest.MapFile{Data: []byte("Intro paragraph.\n\n```asm\nmov rax, 60\n```\n")},
		"builtin/demo/01-hello/gas/.ayra.json":      &fstest.MapFile{Data: []byte(`{"assembler":"gas","entry_file":"main.s"}`)},
		"builtin/demo/01-hello/gas/main.s":          &fstest.MapFile{Data: []byte("_start:\n  mov rax, 60 # @here\n  syscall\n")},
		"builtin/demo/01-hello/gas/solution/main.s": &fstest.MapFile{Data: []byte("_start:\n  mov rax, 60 # @here\n  syscall\n")},
	}
}

// predictPackFS is nasmPackFS with one predict objective whose step also sets
// every optional field that names a file or takes markers.
func predictPackFS(stepFields, checkFields string) fstest.MapFS {
	fsys := nasmPackFS()
	const lesson = "builtin/demo/01-hello/lesson.json"
	fsys[lesson] = &fstest.MapFile{Data: []byte(strings.NewReplacer(
		`"body_file": "steps/01.md",`, `"body_file": "steps/01.md",`+stepFields,
		`{"kind": "builds"}`, `{"kind":"predict","prompt":"P","explain":"E","ask_at":{"marker":"@here"},`+checkFields+`}`,
	).Replace(string(fsys[lesson].Data)))}
	return fsys
}

func TestLoadAcceptsFocusTargets(t *testing.T) {
	for _, target := range []string{"editor", "registers", "stack", "memory", "console", "simd", "watch", "trace", "disasm"} {
		_, _, err := load(predictPackFS(`"focus_target":"`+target+`",`, `"answer":"branch"`))
		assert.NoError(t, err, target)
	}
}

func TestLoadRendersOpenFileAndWrongExplain(t *testing.T) {
	_, lessons, err := load(predictPackFS(`"open_file":"main.s",`,
		`"answer":"value","expr":"$rax","wrong_explain":{" 0x10 ":"See main.s, {{gas:GAS}}{{nasm:NASM}}.","-1":"minus"}`))
	require.NoError(t, err)
	gas, nasm := lessons[0].Variants[0].Steps[0], lessons[0].Variants[1].Steps[0]
	assert.Equal(t, "main.s", gas.OpenFile)
	assert.Equal(t, "main.asm", nasm.OpenFile)

	// Keys are what ParseAnswer gives for a learner's input.
	c := gas.Objectives[0].Check
	for input, want := range map[string]string{"16": "See main.s, GAS.", "0xffffffffffffffff": "minus"} {
		answer, err := ParseAnswer(c, input)
		require.NoError(t, err)
		assert.Equal(t, want, ExplainPrediction(c, answer, false), input)
	}
	assert.Equal(t, "See main.asm, NASM.", nasm.Objectives[0].Check.WrongExplain["16"])
}

func TestLoadAcceptsFloatAndUint(t *testing.T) {
	_, lessons, err := load(predictPackFS("",
		`"answer":"float","expr":"$xmm0.v2_int64[0]","tolerance":0.001,"wrong_explain":{"0.50":"half","1e3":"thousand"}`))
	require.NoError(t, err)
	c := lessons[0].Variants[0].Steps[0].Objectives[0].Check
	assert.InDelta(t, 0.001, c.Tolerance, 0)
	for input, want := range map[string]string{".5": "half", "1000": "thousand", "2": "E"} {
		answer, err := ParseAnswer(c, input)
		require.NoError(t, err)
		assert.Equal(t, want, ExplainPrediction(c, answer, false), input)
	}

	_, lessons, err = load(predictPackFS("", `"answer":"uint","expr":"$rax","wrong_explain":{"-1":"all ones"}`))
	require.NoError(t, err)
	assert.Contains(t, lessons[0].Variants[0].Steps[0].Objectives[0].Check.WrongExplain, "18446744073709551615")

	_, _, err = load(predictPackFS("", `"answer":"float","expr":"*(long*)&float_total"`))
	assert.NoError(t, err, "a symbol named after a type")
}

// A function the learner has yet to write is only in the solution.
func TestLoadChecksInLabel(t *testing.T) {
	const dir = "builtin/demo/01-hello/"
	loadWith := func(check, solution string) error {
		fsys := minimalPackFS()
		fsys[dir+"lesson.json"].Data = []byte(strings.Replace(string(fsys[dir+"lesson.json"].Data), `{"kind": "builds"}`, check, 1))
		if solution == "" {
			delete(fsys, dir+"gas/solution/main.s")
		} else {
			fsys[dir+"gas/solution/main.s"].Data = []byte("_start:\n  mov rax, 60 # @here\n  syscall\n" + solution)
		}
		_, _, err := load(fsys)
		return err
	}
	const inSum = `{"kind":"source_uses","mnemonic":"add","in_label":"sum"}`
	assert.NoError(t, loadWith(inSum, "sum:\n.loop:\n1:\n  add rax, 1\n"))
	assert.NoError(t, loadWith(`{"kind":"source_uses","mnemonic":"mov","in_label":"_start"}`, ""), "no solution, so the starter")
	for check, solution := range map[string]string{
		inSum: "add_up:\n",
		`{"kind":"source_uses","mnemonic":"add","in_label":".loop"}`: "sum:\n.loop:\n",
		`{"kind":"source_uses","mnemonic":"add","in_label":"1"}`:     "sum:\n1:\n",
		`{"kind":"builds","in_label":"_start"}`:                      "sum:\n",
		`{"kind":"stopped_expr","expr":"$rax","in_label":"_start"}`:  "sum:\n",
	} {
		assert.ErrorContains(t, loadWith(check, solution), "in_label", check)
	}
	assert.ErrorContains(t, loadWith(inSum, "add_up:\n"), `no label "sum"`)
	assert.ErrorContains(t, loadWith(inSum, "add_up:\n"), "(local and numeric labels do not count)")
	assert.ErrorContains(t, loadWith(`{"kind":"builds","tolerance":1}`, "sum:\n"), "tolerance")
}

func TestLoadRejectsStepAndCheckFields(t *testing.T) {
	const value = `"answer":"value","expr":"$rax","wrong_explain":`
	cases := []struct {
		name, step, check, want string
	}{
		{"unknown focus_target", `"focus_target":"heap",`, `"answer":"branch"`, "focus_target"},
		{"missing open_file", `"open_file":"nope.s",`, `"answer":"branch"`, "open_file"},
		{"open_file traversal", `"open_file":"../main.s",`, `"answer":"branch"`, "open_file"},
		{"bad value key", "", value + `{"ten":"x"}`, "wrong_explain"},
		{"bad branch key", "", `"answer":"branch","wrong_explain":{"yes":"x"}`, "wrong_explain"},
		{"keys collide", "", value + `{"16":"x","0x10":"y"}`, "wrong_explain"},
		{"unknown answer", "", `"answer":"double","expr":"$rax"`, "answer"},
		{"uint without expr", "", `"answer":"uint"`, "expr"},
		{"float without expr", "", `"answer":"float"`, "expr"},
		{"float lane", "", `"answer":"float","expr":"$xmm0.v2_double[0]"`, "expr"},
		{"float memory", "", `"answer":"float","expr":"*(double*)&total"`, "expr"},
		{"x87 register", "", `"answer":"float","expr":"$st0"`, "expr"},
		{"_Float64 memory", "", `"answer":"float","expr":"*(_Float64*)&total"`, "expr"},
		{"_Float32 lane", "", `"answer":"float","expr":"(_Float32)$rax"`, "expr"},
		{"bare symbol", "", `"answer":"float","expr":" total "`, "*(long*)&total"},
		{"address of a symbol", "", `"answer":"float","expr":"&total"`, "*(long*)&total"},
		{"bad float key", "", `"answer":"float","expr":"$rax","wrong_explain":{"0,5":"x"}`, "wrong_explain"},
		{"float keys collide", "", `"answer":"float","expr":"$rax","wrong_explain":{"0.5":"x",".50":"y"}`, "wrong_explain"},
		{"tolerance on value", "", `"answer":"value","expr":"$rax","tolerance":1`, "tolerance"},
		{"tolerance on uint", "", `"answer":"uint","expr":"$rax","tolerance":1`, "tolerance"},
		{"negative tolerance", "", `"answer":"float","expr":"$rax","tolerance":-1`, "tolerance"},
		{"infinite tolerance", "", `"answer":"float","expr":"$rax","tolerance":1e999`, "tolerance"},
		{"stray braces", "", value + `{"1":"a }} b"}`, "stray braces"},
		{"empty for one syntax", "", value + `{"1":"{{gas:x}}{{nasm:}}"}`, "no text for nasm"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := load(predictPackFS(tc.step, tc.check))
			require.Error(t, err)
			assert.Contains(t, err.Error(), "lesson.json")
			assert.Contains(t, err.Error(), tc.want)
		})
	}

	t.Run("wrong_explain on another kind", func(t *testing.T) {
		fsys := minimalPackFS()
		const lesson = "builtin/demo/01-hello/lesson.json"
		fsys[lesson] = &fstest.MapFile{Data: []byte(strings.Replace(string(fsys[lesson].Data),
			`{"kind": "builds"}`, `{"kind":"builds","wrong_explain":{"1":"x"}}`, 1))}
		_, _, err := load(fsys)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "wrong_explain")
	})
}

func TestLoadRejects(t *testing.T) {
	cloneFS := func() fstest.MapFS {
		src := minimalPackFS()
		out := make(fstest.MapFS, len(src))
		maps.Copy(out, src)
		return out
	}

	cases := []struct {
		name      string
		mutate    func(fstest.MapFS)
		wantFile  string
		wantField string
	}{
		{
			name: "unknown json member hint",
			mutate: func(fs fstest.MapFS) {
				fs["builtin/demo/01-hello/lesson.json"] = &fstest.MapFile{Data: []byte(`{
					"id":"hello","title":"Hello","summary":"S","difficulty":"beginner",
					"steps":[{"id":"s1","title":"S1","body_file":"steps/01.md","hint":"x","objectives":[]}],
					"sources":[{"title":"R","author":"A","url":"https://example.com","license":"MIT","accessed":"2026-12-22","used_for":"U"}]
				}`)}
			},
			wantFile: "lesson.json", wantField: "hint",
		},
		{
			name: "unknown check kind",
			mutate: func(fs fstest.MapFS) {
				fs["builtin/demo/01-hello/lesson.json"] = &fstest.MapFile{Data: []byte(`{
					"id":"hello","title":"Hello","summary":"S","difficulty":"beginner",
					"steps":[{"id":"s1","title":"S1","body_file":"steps/01.md","objectives":[{"id":"o1","label":"L","check":{"kind":"opened_tab"}}]}],
					"sources":[{"title":"R","author":"A","url":"https://example.com","license":"MIT","accessed":"2026-12-22","used_for":"U"}]
				}`)}
			},
			wantFile: "lesson.json", wantField: "kind",
		},
		{
			name: "source_uses without mnemonic",
			mutate: func(fs fstest.MapFS) {
				fs["builtin/demo/01-hello/lesson.json"] = &fstest.MapFile{Data: []byte(`{
					"id":"hello","title":"Hello","summary":"S","difficulty":"beginner",
					"steps":[{"id":"s1","title":"S1","body_file":"steps/01.md","objectives":[{"id":"o1","label":"L","check":{"kind":"source_uses"}}]}],
					"sources":[{"title":"R","author":"A","url":"https://example.com","license":"MIT","accessed":"2026-12-22","used_for":"U"}]
				}`)}
			},
			wantFile: "lesson.json", wantField: "mnemonic",
		},
		{
			name: "predict value without expr",
			mutate: func(fs fstest.MapFS) {
				fs["builtin/demo/01-hello/lesson.json"] = &fstest.MapFile{Data: []byte(`{
					"id":"hello","title":"Hello","summary":"S","difficulty":"beginner",
					"steps":[{"id":"s1","title":"S1","body_file":"steps/01.md","objectives":[{"id":"o1","label":"L","check":{"kind":"predict","ask_at":{"marker":"@here"},"prompt":"?","answer":"value"}}]}],
					"sources":[{"title":"R","author":"A","url":"https://example.com","license":"MIT","accessed":"2026-12-22","used_for":"U"}]
				}`)}
			},
			wantFile: "lesson.json", wantField: "expr",
		},
		{
			name: "predict bad answer",
			mutate: func(fs fstest.MapFS) {
				fs["builtin/demo/01-hello/lesson.json"] = &fstest.MapFile{Data: []byte(`{
					"id":"hello","title":"Hello","summary":"S","difficulty":"beginner",
					"steps":[{"id":"s1","title":"S1","body_file":"steps/01.md","objectives":[{"id":"o1","label":"L","check":{"kind":"predict","ask_at":{"marker":"@here"},"prompt":"?","answer":"maybe"}}]}],
					"sources":[{"title":"R","author":"A","url":"https://example.com","license":"MIT","accessed":"2026-12-22","used_for":"U"}]
				}`)}
			},
			wantFile: "lesson.json", wantField: "answer",
		},
		{
			name: "anchor marker missing from starter",
			mutate: func(fs fstest.MapFS) {
				fs["builtin/demo/01-hello/gas/main.s"] = &fstest.MapFile{Data: []byte("_start:\n  syscall\n")}
			},
			wantFile: "main.s", wantField: "@here",
		},
		{
			name: "anchor marker missing from solution",
			mutate: func(fs fstest.MapFS) {
				fs["builtin/demo/01-hello/gas/solution/main.s"] = &fstest.MapFile{Data: []byte("_start:\n  syscall\n")}
			},
			wantFile: "solution/main.s", wantField: "@here",
		},
		{
			name: "body_file traversal",
			mutate: func(fs fstest.MapFS) {
				fs["builtin/demo/01-hello/lesson.json"] = &fstest.MapFile{Data: []byte(`{
					"id":"hello","title":"Hello","summary":"S","difficulty":"beginner",
					"steps":[{"id":"s1","title":"S1","body_file":"../x.md","objectives":[]}],
					"sources":[{"title":"R","author":"A","url":"https://example.com","license":"MIT","accessed":"2026-12-22","used_for":"U"}]
				}`)}
			},
			wantFile: "lesson.json", wantField: "body_file",
		},
		{
			name: "no sources",
			mutate: func(fs fstest.MapFS) {
				fs["builtin/demo/01-hello/lesson.json"] = &fstest.MapFile{Data: []byte(`{
					"id":"hello","title":"Hello","summary":"S","difficulty":"beginner",
					"steps":[{"id":"s1","title":"S1","body_file":"steps/01.md","objectives":[]}],
					"sources":[]
				}`)}
			},
			wantFile: "lesson.json", wantField: "sources",
		},
		{
			name: "http url",
			mutate: func(fs fstest.MapFS) {
				fs["builtin/demo/01-hello/lesson.json"] = &fstest.MapFile{Data: []byte(`{
					"id":"hello","title":"Hello","summary":"S","difficulty":"beginner",
					"steps":[{"id":"s1","title":"S1","body_file":"steps/01.md","objectives":[]}],
					"sources":[{"title":"R","author":"A","url":"http://example.com","license":"MIT","accessed":"2026-12-22","used_for":"U"}]
				}`)}
			},
			wantFile: "lesson.json", wantField: "url",
		},
		{
			name: "bad accessed date",
			mutate: func(fs fstest.MapFS) {
				fs["builtin/demo/01-hello/lesson.json"] = &fstest.MapFile{Data: []byte(`{
					"id":"hello","title":"Hello","summary":"S","difficulty":"beginner",
					"steps":[{"id":"s1","title":"S1","body_file":"steps/01.md","objectives":[]}],
					"sources":[{"title":"R","author":"A","url":"https://example.com","license":"MIT","accessed":"2026-13-01","used_for":"U"}]
				}`)}
			},
			wantFile: "lesson.json", wantField: "accessed",
		},
		{
			name: "adapted all rights reserved",
			mutate: func(fs fstest.MapFS) {
				fs["builtin/demo/01-hello/lesson.json"] = &fstest.MapFile{Data: []byte(`{
					"id":"hello","title":"Hello","summary":"S","difficulty":"beginner",
					"steps":[{"id":"s1","title":"S1","body_file":"steps/01.md","objectives":[]}],
					"sources":[{"title":"R","author":"A","url":"https://example.com","license":"All rights reserved","accessed":"2026-12-22","used_for":"U","adapted":true}]
				}`)}
			},
			wantFile: "lesson.json", wantField: "adapted",
		},
		{
			name: "adapted without licence file",
			mutate: func(fs fstest.MapFS) {
				fs["builtin/demo/01-hello/lesson.json"] = &fstest.MapFile{Data: []byte(`{
					"id":"hello","title":"Hello","summary":"S","difficulty":"beginner",
					"steps":[{"id":"s1","title":"S1","body_file":"steps/01.md","objectives":[]}],
					"sources":[{"title":"R","author":"A","url":"https://example.com","license":"MIT","accessed":"2026-12-22","used_for":"U","adapted":true}]
				}`)}
			},
			wantFile: "lesson.json", wantField: "-LICENSE.txt",
		},
		{
			name: "duplicate objective id",
			mutate: func(fs fstest.MapFS) {
				fs["builtin/demo/01-hello/lesson.json"] = &fstest.MapFile{Data: []byte(`{
					"id":"hello","title":"Hello","summary":"S","difficulty":"beginner",
					"steps":[{"id":"s1","title":"S1","body_file":"steps/01.md","objectives":[
						{"id":"dup","label":"A","check":{"kind":"builds"}},
						{"id":"dup","label":"B","check":{"kind":"builds"}}
					]}],
					"sources":[{"title":"R","author":"A","url":"https://example.com","license":"MIT","accessed":"2026-12-22","used_for":"U"}]
				}`)}
			},
			wantFile: "lesson.json", wantField: "id",
		},
		{
			name: "duplicate step id",
			mutate: func(fs fstest.MapFS) {
				fs["builtin/demo/01-hello/lesson.json"] = &fstest.MapFile{Data: []byte(`{
					"id":"hello","title":"Hello","summary":"S","difficulty":"beginner",
					"steps":[
						{"id":"dup","title":"A","body_file":"steps/01.md","objectives":[]},
						{"id":"dup","title":"B","body_file":"steps/01.md","objectives":[]}
					],
					"sources":[{"title":"R","author":"A","url":"https://example.com","license":"MIT","accessed":"2026-12-22","used_for":"U"}]
				}`)}
			},
			wantFile: "lesson.json", wantField: "id",
		},
		{
			name: "no gas or nasm directory",
			mutate: func(fs fstest.MapFS) {
				for k := range fs {
					if strings.Contains(k, "/gas/") {
						delete(fs, k)
					}
				}
			},
			wantFile: "lesson.json", wantField: "variant",
		},
		{
			name: "marker halves apart in a page",
			mutate: func(fs fstest.MapFS) {
				fs["builtin/demo/01-hello/steps/01.md"] = &fstest.MapFile{Data: []byte("Text after a {{gas:#}} {{nasm:;}}.\n")}
			},
			wantFile: "lesson.json", wantField: "body_file steps/01.md: unpaired marker",
		},
		{
			name: "marker without its partner in a label",
			mutate: func(fs fstest.MapFS) {
				const p = "builtin/demo/01-hello/lesson.json"
				fs[p] = &fstest.MapFile{Data: []byte(strings.Replace(string(fs[p].Data), `"label": "Builds"`, `"label": "Builds {{gas:x}}"`, 1))}
			},
			wantFile: "lesson.json", wantField: "marker",
		},
		{
			name: "marker in the lesson summary",
			mutate: func(fs fstest.MapFS) {
				const p = "builtin/demo/01-hello/lesson.json"
				fs[p] = &fstest.MapFile{Data: []byte(strings.Replace(string(fs[p].Data), `"summary": "Summary"`, `"summary": "{{gas:G}}{{nasm:N}}"`, 1))}
			},
			wantFile: "lesson.json", wantField: "summary",
		},
		{
			name: "marker in a source title",
			mutate: func(fs fstest.MapFS) {
				const p = "builtin/demo/01-hello/lesson.json"
				fs[p] = &fstest.MapFile{Data: []byte(strings.Replace(string(fs[p].Data), `"title": "Ref"`, `"title": "{{gas:GAS}}{{nasm:NASM}} manual"`, 1))}
			},
			wantFile: "lesson.json", wantField: "/sources/0/title: \"{{gas:GAS}}{{nasm:NASM}} manual\" takes no marker",
		},
		{
			name: "marker in a mnemonic",
			mutate: func(fs fstest.MapFS) {
				const p = "builtin/demo/01-hello/lesson.json"
				fs[p] = &fstest.MapFile{Data: []byte(strings.Replace(string(fs[p].Data), `{"kind": "builds"}`, `{"kind": "source_uses", "mnemonic": "{{gas:movabs}}{{nasm:mov}}"}`, 1))}
			},
			wantFile: "lesson.json", wantField: "/steps/0/objectives/0/check/mnemonic: \"{{gas:movabs}}{{nasm:mov}}\" takes no marker",
		},
		{
			name: "marker in the pack title",
			mutate: func(fs fstest.MapFS) {
				fs["builtin/demo/pack.json"] = &fstest.MapFile{Data: []byte(`{
					"schema_version": 1, "id": "demo", "title": "{{gas:GAS}}{{nasm:NASM}} demo", "lessons": ["01-hello"]
				}`)}
			},
			wantFile: "pack.json", wantField: "/title: \"{{gas:GAS}}{{nasm:NASM}} demo\" takes no marker",
		},
		{
			name: "source for an unknown syntax",
			mutate: func(fs fstest.MapFS) {
				const p = "builtin/demo/01-hello/lesson.json"
				fs[p] = &fstest.MapFile{Data: []byte(strings.Replace(string(fs[p].Data), `"used_for": "Background."`, `"used_for": "Background.", "syntax": "clang"`, 1))}
			},
			wantFile: "lesson.json", wantField: "sources[0].syntax",
		},
		{
			name: "marker in an anchor file",
			mutate: func(fs fstest.MapFS) {
				const p = "builtin/demo/01-hello/lesson.json"
				fs[p] = &fstest.MapFile{Data: []byte(strings.Replace(string(fs[p].Data), `{"marker": "@here"}`, `{"file": "{{gas:main.s}}{{nasm:main.asm}}", "marker": "@here"}`, 1))}
			},
			wantFile: "lesson.json", wantField: "steps[0].highlights[0].file: invalid path",
		},
		{
			name: "label empty for one syntax",
			mutate: func(fs fstest.MapFS) {
				const p = "builtin/demo/01-hello/lesson.json"
				fs[p] = &fstest.MapFile{Data: []byte(strings.Replace(string(fs[p].Data), `"label": "Builds"`, `"label": "{{gas:}}{{nasm:Builds}}"`, 1))}
			},
			wantFile: "lesson.json", wantField: "leaves no text for gas",
		},
		{
			name: "page empty for one syntax",
			mutate: func(fs fstest.MapFS) {
				fs["builtin/demo/01-hello/steps/01.md"] = &fstest.MapFile{Data: []byte("```asm gas\n```\n\n```asm nasm\nmov eax, 60\n```\n")}
			},
			wantFile: "lesson.json", wantField: "steps/01.md: nothing to show for gas",
		},
		{
			name: "no source left for a syntax",
			mutate: func(fs fstest.MapFS) {
				const p = "builtin/demo/01-hello/lesson.json"
				fs[p] = &fstest.MapFile{Data: []byte(strings.Replace(string(fs[p].Data), `"used_for": "Background."`, `"used_for": "Background.", "syntax": "nasm"`, 1))}
			},
			wantFile: "lesson.json", wantField: "sources: none for gas",
		},
		{
			name: "tagged fence without its partner",
			mutate: func(fs fstest.MapFS) {
				fs["builtin/demo/01-hello/steps/01.md"] = &fstest.MapFile{Data: []byte("```asm gas\nmov rax, 60\n```\n")}
			},
			wantFile: "lesson.json", wantField: "body_file steps/01.md: ",
		},
		{
			name: "bad schema_version",
			mutate: func(fs fstest.MapFS) {
				fs["builtin/demo/pack.json"] = &fstest.MapFile{Data: []byte(`{
					"schema_version": 2, "id": "demo", "title": "Demo", "lessons": ["01-hello"]
				}`)}
			},
			wantFile: "pack.json", wantField: "schema_version",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fsys := cloneFS()
			tc.mutate(fsys)
			_, _, err := load(fsys)
			require.Error(t, err, "expected error naming %q and %q, got nil", tc.wantFile, tc.wantField)
			msg := err.Error()
			assert.Contains(t, msg, tc.wantFile)
			assert.Contains(t, msg, tc.wantField)
		})
	}
}
