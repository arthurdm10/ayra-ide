package tutorial

import (
	"maps"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
)

func TestLoadEmbedded(t *testing.T) {
	packs, lessons, err := LoadEmbedded()
	if err != nil {
		t.Fatalf("LoadEmbedded failed: %v", err)
	}
	if len(packs) != 5 {
		t.Fatalf("packs = %d, want 5", len(packs))
	}
	if len(lessons) != 34 {
		t.Fatalf("lessons = %d, want 34", len(lessons))
	}
	var want, got []string
	for _, p := range packs {
		for _, dir := range p.Lessons {
			want = append(want, p.ID+"/"+dir)
		}
	}
	for _, l := range lessons {
		got = append(got, l.PackID+"/"+l.Dir)
	}
	if !slices.Equal(got, want) {
		t.Errorf("lesson order = %q, want %q", got, want)
	}
	steps, objs := 0, 0
	for _, l := range lessons {
		steps += len(l.Steps)
		for _, s := range l.Steps {
			objs += len(s.Objectives)
		}
		for _, v := range l.Variants {
			for p := range v.Files {
				if strings.HasPrefix(p, "solution/") || p == "solution" {
					t.Errorf("lesson %s variant %s leaked solution path %q into Files", l.ID, v.Syntax, p)
				}
			}
		}
	}
	if steps != 133 {
		t.Errorf("steps = %d, want 133", steps)
	}
	if objs != 140 {
		t.Errorf("objectives = %d, want 140", objs)
	}
}

// The Learn panel shows 32 columns of code at the default window size and font.
// A longer line wraps, and a wrapped table loses its columns.
func TestCodeBlocksFitLearnPanel(t *testing.T) {
	// Messages quoted from other programs keep their exact text.
	quoted := []string{
		"main.s:8: Error: no such instruction: `mvo rax,60'",
		`callee-saved rbx changed across "call ..." at 0x...: 0x9b -> 0x28`,
	}
	_, lessons, err := LoadEmbedded()
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range lessons {
		for _, s := range l.Steps {
			for _, b := range s.Body {
				if !b.Code {
					continue
				}
				for line := range strings.Lines(b.Text) {
					line = strings.TrimRight(line, "\n")
					if n := len(line); n > 32 && !slices.Contains(quoted, line) {
						t.Errorf("%s/%s: %d columns: %s", l.PackID, s.ID, n, line)
					}
				}
			}
		}
	}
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
	if err != nil {
		t.Fatal(err)
	}
	if len(lessons) != 2 {
		t.Fatalf("lessons = %d, want 2", len(lessons))
	}
	for i, want := range []Pack{{ID: "demo", Title: "Demo"}, {ID: "extra", Title: "Extra"}} {
		if l := lessons[i]; l.PackID != want.ID || l.PackTitle != want.Title {
			t.Errorf("lessons[%d] pack = %q %q, want %q %q", i, l.PackID, l.PackTitle, want.ID, want.Title)
		}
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
		"builtin/demo/01-hello/gas/.asmide.json":    &fstest.MapFile{Data: []byte(`{"assembler":"gas","entry_file":"main.s"}`)},
		"builtin/demo/01-hello/gas/main.s":          &fstest.MapFile{Data: []byte("_start:\n  mov rax, 60 # @here\n  syscall\n")},
		"builtin/demo/01-hello/gas/solution/main.s": &fstest.MapFile{Data: []byte("_start:\n  mov rax, 60 # @here\n  syscall\n")},
	}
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
			if err == nil {
				t.Fatalf("expected error naming %q and %q, got nil", tc.wantFile, tc.wantField)
			}
			msg := err.Error()
			if !strings.Contains(msg, tc.wantFile) || !strings.Contains(msg, tc.wantField) {
				t.Errorf("error %q does not contain file %q and field %q", msg, tc.wantFile, tc.wantField)
			}
		})
	}
}
