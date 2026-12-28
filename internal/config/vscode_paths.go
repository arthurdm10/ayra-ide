package config

import (
	"os"
	"path/filepath"
)

// DefaultVSCodeEditors returns the usual locations of VS Code, VS Code OSS,
// Cursor and VSCodium for the current user on Linux, macOS and Windows, whether
// or not the editors are installed. VSCodium is the exception: it keeps its
// extensions in the folder of VS Code OSS, so it is listed only once it has a
// settings folder.
//
// The paths under the home and settings folders are the same on every system.
// Those of built-in themes belong to one system each and are ignored elsewhere;
// none is known for Windows.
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
	editors := []VSCodeEditor{
		{
			Name: "VS Code",
			ExtensionDirs: []string{
				filepath.Join(home, ".vscode", "extensions"),
				"/usr/share/code/resources/app/extensions",
				"/opt/visual-studio-code/resources/app/extensions",
				"/snap/code/current/usr/share/code/resources/app/extensions",
				"/Applications/Visual Studio Code.app/Contents/Resources/app/extensions",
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
	codium := settings("VSCodium")
	if _, err := os.Stat(filepath.Dir(codium)); codium != "" && err == nil {
		editors = append(editors, VSCodeEditor{
			Name: "VSCodium",
			ExtensionDirs: []string{
				filepath.Join(home, ".vscode-oss", "extensions"),
				"/usr/share/codium/resources/app/extensions",
				"/snap/codium/current/usr/share/codium/resources/app/extensions",
			},
			SettingsPath: codium,
		})
	}
	return editors
}
