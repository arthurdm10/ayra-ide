//go:build !linux

package config

// DefaultVSCodeEditors returns nil: the locations are only known for Linux, so
// themes have to be opened from a file.
func DefaultVSCodeEditors() []VSCodeEditor { return nil }
