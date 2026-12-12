//go:build windows

package platform

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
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

func osHermesHomeDir(home string) string {
	if localAppData := os.Getenv("LOCALAPPDATA"); localAppData != "" {
		return filepath.Join(localAppData, "hermes")
	}
	return filepath.Join(home, ".hermes")
}

func osExtraApps() map[string][]string {
	return nil
}

func osAppInstalled(string) (string, bool) {
	return "", false
}

func osExtraBinDirs() []string {
	return nil
}

func osPlatformDetails() (osName, osVersion, cpu string) {
	osName = "Windows"
	if out, err := exec.Command("cmd", "/c", "ver").Output(); err == nil {
		s := string(out)
		if idx := strings.Index(s, "[Version "); idx >= 0 {
			rest := s[idx+len("[Version "):]
			if end := strings.Index(rest, "]"); end >= 0 {
				osVersion = strings.TrimSpace(rest[:end])
			}
		}
	}
	cpu = strings.TrimSpace(os.Getenv("PROCESSOR_IDENTIFIER"))
	return osName, osVersion, cpu
}
