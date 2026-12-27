// Package filedialog asks the user for a file or folder with the dialog of their
// desktop. It knows nothing about workspaces: callers decide what a path means.
//
// The XDG desktop portal comes first, because it shows the file chooser the
// desktop is configured to use. zenity and kdialog stand in where no portal
// answers.
package filedialog

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
)

// ErrCanceled means the user closed the dialog without choosing anything.
var ErrCanceled = errors.New("selection canceled")

// Mode is what the dialog asks for.
type Mode uint8

// OpenFile and OpenFolder ask for something that exists. SaveFile asks for a
// place to write; the dialog itself confirms replacing a file.
const (
	OpenFile Mode = iota
	OpenFolder
	SaveFile
)

// Request describes one dialog.
type Request struct {
	Mode  Mode
	Title string
	Dir   string // absolute folder to start in, or "" for the dialog's own choice
	Name  string // suggested file name, for SaveFile
}

// Pick shows the dialog and returns the absolute path chosen. It blocks until the
// user answers, so call it off the frame loop; canceling ctx closes the dialog.
// It returns ErrCanceled when the user backs out, and an error that says what to
// install when the system has no file dialog.
func Pick(ctx context.Context, req Request) (string, error) {
	path, portalErr := pickPortal(ctx, req)
	if portalErr == nil || errors.Is(portalErr, ErrCanceled) {
		return path, portalErr
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	for _, tool := range []string{"zenity", "kdialog"} {
		if bin, err := exec.LookPath(tool); err == nil {
			return runTool(ctx, bin, toolArgs(tool, req))
		}
	}
	return "", fmt.Errorf("no system file dialog: install an xdg-desktop-portal backend, zenity or kdialog (%w)", portalErr)
}

func runTool(ctx context.Context, bin string, args []string) (string, error) {
	out, err := exec.CommandContext(ctx, bin, args...).Output()
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return "", ctxErr
		}
		if exitErr, ok := errors.AsType[*exec.ExitError](err); ok && exitErr.ExitCode() == 1 {
			return "", ErrCanceled
		}
		return "", fmt.Errorf("%s: %w", filepath.Base(bin), err)
	}
	path := strings.TrimRight(string(out), "\r\n")
	if path == "" {
		return "", ErrCanceled
	}
	return path, nil
}

// toolArgs returns the arguments that make zenity or kdialog show req.
func toolArgs(tool string, req Request) []string {
	if tool == "kdialog" {
		mode := map[Mode]string{
			OpenFile:   "--getopenfilename",
			OpenFolder: "--getexistingdirectory",
			SaveFile:   "--getsavefilename",
		}[req.Mode]
		return []string{"--title", req.Title, mode, filepath.Join(cmp.Or(req.Dir, "."), req.Name)}
	}
	args := []string{"--file-selection", "--title=" + req.Title}
	switch req.Mode {
	case OpenFolder:
		args = append(args, "--directory")
	case SaveFile:
		args = append(args, "--save", "--confirm-overwrite") // zenity 4 always confirms and ignores the flag
	}
	start := req.Name
	if req.Dir != "" {
		start = strings.TrimRight(req.Dir, "/") + "/" + req.Name // the slash opens the folder instead of selecting it
	}
	if start != "" {
		args = append(args, "--filename="+start)
	}
	return args
}
