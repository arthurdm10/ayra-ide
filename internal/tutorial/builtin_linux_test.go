package tutorial_test

import (
	"maps"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/arthurdm10/ayra-ide/internal/toolchain"
	"github.com/arthurdm10/ayra-ide/internal/tutorial"
	"github.com/arthurdm10/ayra-ide/internal/workspace"
)

func TestBuiltinLessonsGrade(t *testing.T) {
	_, lessons, err := tutorial.LoadEmbedded()
	require.NoError(t, err, "LoadEmbedded")
	type assembler struct {
		name    string
		backend toolchain.Backend
	}
	// Learners can switch a GAS lesson to Clang, so it has to work with both.
	assemblers := map[string][]assembler{
		"gas":  {{"gas", toolchain.GASBackend{}}, {"clang", toolchain.ClangBackend{}}},
		"nasm": {{"nasm", toolchain.NASMBackend{}}},
	}

	for _, l := range lessons {
		for _, v := range l.Variants {
			for _, as := range assemblers[v.Syntax] {
				name := l.ID + "/" + as.name
				t.Run(name, func(t *testing.T) {
					backend := as.backend
					if !backend.Available() {
						if as.name == "clang" {
							t.Skip("clang is not installed")
						}
						require.FailNow(t, "backend "+as.name+" unavailable")
					}

					// Materialize solution = starter overlaid with solution.
					solDir := t.TempDir()
					merged := make(map[string][]byte, len(v.Files)+len(v.Solution))
					maps.Copy(merged, v.Files)
					maps.Copy(merged, v.Solution)
					writeFiles(t, solDir, merged)
					// The project file decides about libc and arguments, as it
					// does when the learner presses Run Tests.
					proj, warnings, err := workspace.LoadProjectConfig(solDir)
					require.NoError(t, err, "project file: err=%v warnings=%v", err, warnings)
					require.Empty(t, warnings, "project file: err=%v warnings=%v", err, warnings)

					entrySrc := string(merged[v.EntryFile])
					solBR, err := backend.Build(t.Context(), toolchain.BuildRequest{
						Source:   entrySrc,
						WorkDir:  solDir,
						LinkLibc: proj.LinkLibc,

						IncludePaths: proj.IncludePaths,
					})
					if solBR != nil {
						t.Cleanup(func() { _ = solBR.Cleanup() })
					}
					require.NoError(t, err, "solution build failed")

					cases, err := toolchain.LoadTestcases(filepath.Join(solDir, "tests"))
					require.NoError(t, err, "load solution tests")
					require.NotEmpty(t, cases, "lesson %s has no testcases", name)
					for _, tc := range cases {
						res, err := toolchain.RunTestcase(t.Context(), solBR.BinaryPath, proj.Args, tc, solDir, 5*time.Second)
						require.NoError(t, err, "solution case %s failed: res=%+v err=%v", tc.Name, res, err)
						require.True(t, res.Pass, "solution case %s failed: res=%+v err=%v", tc.Name, res, err)
					}

					// Every source_uses objective passes on the solution entry file.
					in := tutorial.Inputs{
						EntryFile:   v.EntryFile,
						Built:       true,
						BuildOK:     true,
						BuiltSource: entrySrc,
					}
					for _, step := range v.Steps {
						for _, o := range step.Objectives {
							if o.Check.Kind != "source_uses" {
								continue
							}
							got := tutorial.Evaluate(tutorial.Step{Objectives: []tutorial.Objective{o}}, in, nil)
							if assert.Len(t, got, 1, "solution failed source_uses %s/%s (mnemonic=%s, negate=%v)", step.ID, o.ID, o.Check.Mnemonic, o.Check.Negate) {
								assert.Equal(t, o.ID, got[0], "solution failed source_uses %s/%s (mnemonic=%s, negate=%v)", step.ID, o.ID, o.Check.Mnemonic, o.Check.Negate)
							}
						}
					}

					// Untouched starter fails to build OR fails at least one test case.
					startDir := t.TempDir()
					writeFiles(t, startDir, v.Files)
					startBR, err := backend.Build(t.Context(), toolchain.BuildRequest{
						Source:   string(v.Files[v.EntryFile]),
						WorkDir:  startDir,
						LinkLibc: proj.LinkLibc,

						IncludePaths: proj.IncludePaths,
					})
					if startBR != nil {
						t.Cleanup(func() { _ = startBR.Cleanup() })
					}
					if err == nil {
						anyFailed := false
						for _, tc := range cases {
							res, rErr := toolchain.RunTestcase(t.Context(), startBR.BinaryPath, proj.Args, tc, startDir, 5*time.Second)
							if rErr != nil || !res.Pass {
								anyFailed = true
								break
							}
						}
						require.True(t, anyFailed, "untouched starter unexpectedly passed all test cases")
					}
				})
			}
		}
	}
}

func writeFiles(t *testing.T, root string, files map[string][]byte) {
	t.Helper()
	for rel, data := range files {
		full := filepath.Join(root, filepath.FromSlash(rel))
		require.NoError(t, os.MkdirAll(filepath.Dir(full), 0o755))
		require.NoError(t, os.WriteFile(full, data, 0o644))
	}
}
