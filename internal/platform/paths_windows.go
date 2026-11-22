//go:build windows

package platform

import (
	"os"
	"path/filepath"
)

func osConfigDir() (string, error) {
	if appData := os.Getenv("APPDATA"); appData != "" {
		return filepath.Join(appData, "amb"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, "AppData", "Roaming", "amb"), nil
}

func osDataDir() (string, error) {
	if localAppData := os.Getenv("LOCALAPPDATA"); localAppData != "" {
		return filepath.Join(localAppData, "amb"), nil
	}
	return osConfigDir()
}

func osExtraApps() map[string][]string {
	return nil
}
