// Package userdirs is the one place that decides where marginctl keeps its
// per-user files. It uses only the standard library.
//
// The three directories follow different rules on purpose, to keep every file
// where existing users already have it: the config and data directories use
// XDG-style lookups on every OS, while the auth-store directory uses the
// platform's native location (Application Support on macOS, APPDATA on
// Windows). In particular, unnamed-buffer swap data lives under the data
// directory (~/.local/share on macOS) while the auth store does not.
package userdirs

import (
	"os"
	"path/filepath"
	"runtime"
)

const appDir = "marginctl"

// Env holds every input the resolvers read, so each rule can be tested for any
// OS on any machine.
type Env struct {
	GOOS          string
	Home          string // os.UserHomeDir result; empty when unavailable
	XDGConfigHome string
	XDGDataHome   string
	AppData       string
}

// CurrentEnv reads the live process environment.
func CurrentEnv() Env {
	home, _ := os.UserHomeDir()
	return Env{
		GOOS:          runtime.GOOS,
		Home:          home,
		XDGConfigHome: os.Getenv("XDG_CONFIG_HOME"),
		XDGDataHome:   os.Getenv("XDG_DATA_HOME"),
		AppData:       os.Getenv("APPDATA"),
	}
}

// ConfigDir is $XDG_CONFIG_HOME/marginctl, else ~/.config/marginctl on every
// OS. It is empty when neither base is available.
func ConfigDir() string { return ConfigDirFor(CurrentEnv()) }

// DataDir is $XDG_DATA_HOME/marginctl, else ~/.local/share/marginctl on every
// OS. It is empty when neither base is available.
func DataDir() string { return DataDirFor(CurrentEnv()) }

// AuthDir is the directory holding the auth store. Reason is non-empty, and
// dir empty, when the platform's base directory is unavailable.
func AuthDir() (dir, reason string) { return AuthDirFor(CurrentEnv()) }

func ConfigDirFor(e Env) string {
	if e.XDGConfigHome != "" {
		return filepath.Join(e.XDGConfigHome, appDir)
	}
	if e.Home == "" {
		return ""
	}
	return filepath.Join(e.Home, ".config", appDir)
}

func DataDirFor(e Env) string {
	if e.XDGDataHome != "" {
		return filepath.Join(e.XDGDataHome, appDir)
	}
	if e.Home == "" {
		return ""
	}
	return filepath.Join(e.Home, ".local", "share", appDir)
}

func AuthDirFor(e Env) (dir, reason string) {
	switch e.GOOS {
	case "windows":
		if e.AppData == "" {
			return "", "APPDATA is unset"
		}
		return filepath.Join(e.AppData, appDir), ""
	case "darwin":
		if e.Home == "" {
			return "", "home directory is unavailable"
		}
		return filepath.Join(e.Home, "Library", "Application Support", appDir), ""
	default:
		if e.XDGDataHome != "" {
			return filepath.Join(e.XDGDataHome, appDir), ""
		}
		if e.Home == "" {
			return "", "XDG_DATA_HOME is unset and home directory is unavailable"
		}
		return filepath.Join(e.Home, ".local", "share", appDir), ""
	}
}
