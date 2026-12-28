//go:build !linux && !darwin && !windows

package workspace

import "errors"

func renameExclusive(_, _ string) error { return errors.ErrUnsupported }
