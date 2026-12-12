//go:build linux

package platform

import (
	"os"
	"path/filepath"
	"strings"
)

func osConfigDir() (string, error) {
	if xdg := os.Getenv("XDG_CONFIG_HOME"); xdg != "" {
		return filepath.Join(xdg, "amb"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config", "amb"), nil
}

func osDataDir() (string, error) {
	if xdg := os.Getenv("XDG_DATA_HOME"); xdg != "" {
		return filepath.Join(xdg, "amb"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".local", "share", "amb"), nil
}

func osHermesHomeDir(home string) string {
	return filepath.Join(home, ".hermes")
}

func osExtraApps() map[string][]string {
	return nil
}

func osAppInstalled(string) (string, bool) {
	return "", false
}

func osExtraBinDirs() []string {
	dirs := []string{"/usr/local/bin"}
	if home, err := os.UserHomeDir(); err == nil {
		dirs = append(dirs,
			filepath.Join(home, ".local", "bin"),
			filepath.Join(home, ".bun", "bin"),
			filepath.Join(home, ".cargo", "bin"),
			filepath.Join(home, "go", "bin"),
			filepath.Join(home, ".npm-global", "bin"),
			filepath.Join(home, ".volta", "bin"),
		)
	}
	return dirs
}

func osPlatformDetails() (osName, osVersion, cpu string) {
	if data, err := os.ReadFile("/etc/os-release"); err == nil {
		var pretty, name string
		for _, line := range strings.Split(string(data), "\n") {
			k, v, ok := strings.Cut(line, "=")
			if !ok {
				continue
			}
			v = strings.Trim(strings.TrimSpace(v), `"'`)
			switch k {
			case "PRETTY_NAME":
				pretty = v
			case "NAME":
				name = v
			case "VERSION_ID":
				osVersion = v
			}
		}
		if pretty != "" {
			osName = pretty
		} else if name != "" {
			osName = name
		}
	}
	if osName == "" {
		osName = "Linux"
	}
	if data, err := os.ReadFile("/proc/cpuinfo"); err == nil {
		for _, line := range strings.Split(string(data), "\n") {
			k, v, ok := strings.Cut(line, ":")
			if ok && strings.TrimSpace(k) == "model name" {
				cpu = strings.TrimSpace(v)
				break
			}
		}
	}
	return osName, osVersion, cpu
}
