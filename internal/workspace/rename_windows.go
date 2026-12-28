package workspace

import "golang.org/x/sys/windows"

// Without MOVEFILE_REPLACE_EXISTING the call fails when newPath exists.
func renameExclusive(oldPath, newPath string) error {
	from, err := windows.UTF16PtrFromString(oldPath)
	if err != nil {
		return err
	}
	to, err := windows.UTF16PtrFromString(newPath)
	if err != nil {
		return err
	}
	return windows.MoveFileEx(from, to, 0)
}
