package tutorial

import (
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/arthurdm10/ayra-ide/internal/workspace"
)

const (
	progressVersion  = 1
	maxProgressBytes = 1 << 20 // 1 MiB cap
)

// Prediction stores a revealed learner prediction and its actual runtime value.
type Prediction struct {
	Answer string `json:"answer"`
	Actual string `json:"actual"`
	Right  bool   `json:"right"`
}

// LessonProgress records a learner's step, passed objectives, revealed
// predictions, and completion state for one lesson variant.
type LessonProgress struct {
	Step        int                   `json:"step"`
	Passed      []string              `json:"passed,omitempty"`
	Predictions map[string]Prediction `json:"predictions,omitempty"`
	Completed   bool                  `json:"completed,omitzero"`
}

// Progress is the persisted tutorials_progress.json document.
type Progress struct {
	Version  int                       `json:"version"`
	ReturnTo string                    `json:"return_to,omitempty"`
	Syntax   string                    `json:"syntax,omitempty"` // version of the lessons to list, "gas" when empty
	Lessons  map[string]LessonProgress `json:"lessons,omitempty"`
}

// Key returns the canonical progress map key for lesson l and syntax.
func Key(l Lesson, syntax string) string {
	return l.PackID + "/" + l.ID + "/" + syntax
}

func emptyProgress() Progress {
	return Progress{
		Version: progressVersion,
		Lessons: make(map[string]LessonProgress),
	}
}

// LoadProgress reads progress from path. A missing file yields empty progress
// with no warning. Corrupt JSON, files over 1 MiB, or unknown versions yield
// empty progress with a human-readable warning.
func LoadProgress(path string) (Progress, string) {
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return emptyProgress(), ""
		}
		return emptyProgress(), fmt.Sprintf("could not read tutorial progress (%s): %v", path, err)
	}
	defer func() { _ = f.Close() }()

	data, err := io.ReadAll(io.LimitReader(f, maxProgressBytes+1))
	if err != nil {
		return emptyProgress(), fmt.Sprintf("could not read tutorial progress (%s): %v", path, err)
	}
	if len(data) > maxProgressBytes {
		return emptyProgress(), fmt.Sprintf("tutorial progress file exceeds 1 MiB (%s); starting fresh", path)
	}

	var p Progress
	if err := json.Unmarshal(data, &p); err != nil {
		return emptyProgress(), fmt.Sprintf("corrupt tutorial progress (%s): %v; starting fresh", path, err)
	}
	if p.Version != progressVersion {
		return emptyProgress(), fmt.Sprintf("unsupported tutorial progress version %d (%s); starting fresh", p.Version, path)
	}
	if p.Lessons == nil {
		p.Lessons = make(map[string]LessonProgress)
	}
	return p, ""
}

// SaveProgress writes p atomically to path with mode 0600.
func SaveProgress(path string, p Progress) error {
	p.Version = progressVersion
	data, err := json.Marshal(p, jsontext.WithIndent("  "))
	if err != nil {
		return fmt.Errorf("marshal tutorial progress: %w", err)
	}
	data = append(data, '\n')
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create progress directory: %w", err)
	}
	return workspace.WriteFileAtomic(path, data, 0o600)
}
