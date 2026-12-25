package tutorial

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestProgressRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tutorials_progress.json")
	want := Progress{
		Version:  1,
		ReturnTo: "/home/user/proj",
		Lessons: map[string]LessonProgress{
			"first-steps/first-program/gas": {
				Step:   2,
				Passed: []string{"fix/builds"},
				Predictions: map[string]Prediction{
					"s/p1": {Answer: "5", Actual: "47", Right: false},
				},
				Completed: true,
			},
		},
	}
	require.NoError(t, SaveProgress(path, want), "SaveProgress")
	info, err := os.Stat(path)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o600), info.Mode().Perm(), "mode")
	got, warn := LoadProgress(path)
	require.Empty(t, warn, "unexpected warning")
	require.Equal(t, 1, got.Version)
	require.Equal(t, want.ReturnTo, got.ReturnTo)
	lp := got.Lessons["first-steps/first-program/gas"]
	require.Equal(t, 2, lp.Step, "unexpected lesson progress: %+v", lp)
	require.True(t, lp.Completed, "unexpected lesson progress: %+v", lp)
	require.Len(t, lp.Passed, 1, "unexpected lesson progress: %+v", lp)
	require.Equal(t, "fix/builds", lp.Passed[0], "unexpected lesson progress: %+v", lp)
	pr := lp.Predictions["s/p1"]
	require.Equal(t, "5", pr.Answer, "unexpected prediction: %+v", pr)
	require.Equal(t, "47", pr.Actual, "unexpected prediction: %+v", pr)
	require.False(t, pr.Right, "unexpected prediction: %+v", pr)
}

func TestLoadProgressErrors(t *testing.T) {
	dir := t.TempDir()

	// Missing file -> empty progress, no warning.
	p, warn := LoadProgress(filepath.Join(dir, "missing.json"))
	require.Empty(t, warn)
	require.Equal(t, 1, p.Version)
	require.Empty(t, p.Lessons)

	// Corrupt JSON -> warning.
	corrupt := filepath.Join(dir, "corrupt.json")
	require.NoError(t, os.WriteFile(corrupt, []byte("{bad"), 0o600))
	corruptGot, corruptWarn := LoadProgress(corrupt)
	require.NotEmpty(t, corruptWarn, "corrupt: got %+v", corruptGot)
	require.Empty(t, corruptGot.Lessons, "corrupt: warn=%q", corruptWarn)

	// Oversized file (> 1 MiB) -> warning.
	big := filepath.Join(dir, "big.json")
	require.NoError(t, os.WriteFile(big, []byte(strings.Repeat(" ", (1<<20)+10)), 0o600))
	bigGot, bigWarn := LoadProgress(big)
	require.NotEmpty(t, bigWarn, "big: got %+v", bigGot)
	require.Empty(t, bigGot.Lessons, "big: warn=%q", bigWarn)

	// Unknown version -> warning.
	badVer := filepath.Join(dir, "ver.json")
	require.NoError(t, os.WriteFile(badVer, []byte(`{"version":99}`), 0o600))
	badVerGot, badVerWarn := LoadProgress(badVer)
	require.NotEmpty(t, badVerWarn, "bad version: got %+v", badVerGot)
	require.Empty(t, badVerGot.Lessons, "bad version: warn=%q", badVerWarn)
}
