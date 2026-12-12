//go:build darwin

package platform

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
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

func osHermesHomeDir(home string) string {
	return filepath.Join(home, ".hermes")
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

func osAppInstalled(appName string) (string, bool) {
	if appName == "" {
		return "", false
	}
	bundle := appName + ".app"
	sysPath := filepath.Join("/Applications", bundle)
	if _, err := os.Stat(sysPath); err == nil {
		return sysPath, true
	}
	if home, err := os.UserHomeDir(); err == nil {
		userPath := filepath.Join(home, "Applications", bundle)
		if _, err := os.Stat(userPath); err == nil {
			return userPath, true
		}
	}
	return "", false
}

func osExtraBinDirs() []string {
	dirs := []string{"/opt/homebrew/bin", "/usr/local/bin"}
	if home, err := os.UserHomeDir(); err == nil {
		dirs = append(dirs,
			filepath.Join(home, ".local", "bin"),
			filepath.Join(home, ".bun", "bin"),
			filepath.Join(home, ".cargo", "bin"),
			filepath.Join(home, "go", "bin"),
			filepath.Join(home, ".npm-global", "bin"),
			filepath.Join(home, ".volta", "bin"),
		)
		if nvmBins, err := filepath.Glob(filepath.Join(home, ".nvm", "versions", "node", "*", "bin")); err == nil {
			dirs = append(dirs, nvmBins...)
		}
	}
	return dirs
}

var darwinMajorNames = map[string]string{
	"11": "macOS Big Sur",
	"12": "macOS Monterey",
	"13": "macOS Ventura",
	"14": "macOS Sonoma",
	"15": "macOS Sequoia",
	"26": "macOS Tahoe",
	"27": "macOS Golden Gate",
}

func osPlatformDetails() (osName, osVersion, cpu string) {
	if out, err := exec.Command("sw_vers", "-productName").Output(); err == nil {
		osName = strings.TrimSpace(string(out))
	}
	if osName == "" {
		osName = "macOS"
	}
	if out, err := exec.Command("sw_vers", "-productVersion").Output(); err == nil {
		osVersion = strings.TrimSpace(string(out))
	}
	if osName == "macOS" && osVersion != "" {
		major := strings.SplitN(osVersion, ".", 2)[0]
		if mapped, ok := darwinMajorNames[major]; ok {
			osName = mapped
		}
	}
	if out, err := exec.Command("sysctl", "-n", "machdep.cpu.brand_string").Output(); err == nil {
		cpu = strings.TrimSpace(string(out))
	}
	return osName, osVersion, cpu
}
