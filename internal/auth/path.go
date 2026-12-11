package auth

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"

	"github.com/ShayCichocki/marginctl/internal/userdirs"
)

type PathEnv struct {
	GOOS        string
	XDGDataHome string
	HomeDir     string
	AppData     string
}

func DefaultPathEnv() PathEnv {
	home, _ := os.UserHomeDir()
	return PathEnv{
		GOOS:        runtime.GOOS,
		XDGDataHome: os.Getenv("XDG_DATA_HOME"),
		HomeDir:     home,
		AppData:     os.Getenv("APPDATA"),
	}
}

func AuthStorePath() (string, error) {
	return AuthStorePathFor(DefaultPathEnv())
}

func AuthStorePathFor(env PathEnv) (string, error) {
	dir, reason := userdirs.AuthDirFor(userdirs.Env{
		GOOS:        env.GOOS,
		Home:        env.HomeDir,
		XDGDataHome: env.XDGDataHome,
		AppData:     env.AppData,
	})
	if reason != "" {
		return "", authStorePathError(reason)
	}
	return filepath.Join(dir, "auth.json"), nil
}

func authStorePathError(reason string) error {
	return fmt.Errorf("cannot determine marginctl auth store path: %w", errors.New(reason))
}
