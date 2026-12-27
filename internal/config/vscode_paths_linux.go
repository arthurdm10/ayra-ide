package config

import (
	"os"
	"path/filepath"
)

// DefaultVSCodeEditors returns the usual locations of VS Code, VS Code OSS and
// Cursor for the current user, whether or not they are installed.
func DefaultVSCodeEditors() []VSCodeEditor {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	settings := func(app string) string {
		dir, err := os.UserConfigDir()
		if err != nil {
			return ""
		}
		return filepath.Join(dir, app, "User", "settings.json")
	}
	return []VSCodeEditor{
		{
			Name: "VS Code",
			ExtensionDirs: []string{
				filepath.Join(home, ".vscode", "extensions"),
				"/usr/share/code/resources/app/extensions",
				"/opt/visual-studio-code/resources/app/extensions",
			},
			SettingsPath: settings("Code"),
		},
		{
			Name:          "VS Code OSS",
			ExtensionDirs: []string{filepath.Join(home, ".vscode-oss", "extensions"), "/usr/lib/code/extensions"},
			SettingsPath:  settings("Code - OSS"),
		},
		{
			Name:          "Cursor",
			ExtensionDirs: []string{filepath.Join(home, ".cursor", "extensions"), "/usr/share/cursor/resources/app/extensions"},
			SettingsPath:  settings("Cursor"),
		},
	}
}
