//go:build darwin

package platform

import (
	"os"
	"path/filepath"
)

func osConfigDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, "Library", "Application Support", "amb"), nil
}

func osDataDir() (string, error) {
	return osConfigDir()
}

func osExtraApps() map[string][]string {
	apps := map[string][]string{}
	candidates := map[string]string{
		"Visual Studio Code.app": "vscode",
		"Cursor.app":             "cursor",
		"Zed.app":                "zed",
		"Docker.app":             "docker-desktop",
		"OrbStack.app":           "orbstack",
	}
	for appName, label := range candidates {
		if _, err := os.Stat(filepath.Join("/Applications", appName)); err == nil {
			apps["desktop_apps"] = append(apps["desktop_apps"], label)
		}
	}
	return apps
}
