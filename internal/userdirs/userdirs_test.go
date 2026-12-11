package userdirs

import (
	"path/filepath"
	"testing"
)

func TestResolversForEveryOSAndEnvironmentCombination(t *testing.T) {
	j := filepath.Join
	oses := []string{"linux", "darwin", "windows", "freebsd"}
	for _, goos := range oses {
		for _, xdgC := range []string{"", "/xc"} {
			for _, xdgD := range []string{"", "/xd"} {
				for _, home := range []string{"", "/h"} {
					for _, app := range []string{"", "/a"} {
						e := Env{GOOS: goos, Home: home, XDGConfigHome: xdgC, XDGDataHome: xdgD, AppData: app}

						wantCfg := ""
						switch {
						case xdgC != "":
							wantCfg = j("/xc", "marginctl")
						case home != "":
							wantCfg = j("/h", ".config", "marginctl")
						}
						if got := ConfigDirFor(e); got != wantCfg {
							t.Errorf("ConfigDirFor(%+v) = %q, want %q", e, got, wantCfg)
						}

						wantData := ""
						switch {
						case xdgD != "":
							wantData = j("/xd", "marginctl")
						case home != "":
							wantData = j("/h", ".local", "share", "marginctl")
						}
						if got := DataDirFor(e); got != wantData {
							t.Errorf("DataDirFor(%+v) = %q, want %q", e, got, wantData)
						}

						wantAuth, wantBad := "", false
						switch goos {
						case "windows":
							if app == "" {
								wantBad = true
							} else {
								wantAuth = j("/a", "marginctl")
							}
						case "darwin":
							if home == "" {
								wantBad = true
							} else {
								wantAuth = j("/h", "Library", "Application Support", "marginctl")
							}
						default:
							switch {
							case xdgD != "":
								wantAuth = j("/xd", "marginctl")
							case home != "":
								wantAuth = j("/h", ".local", "share", "marginctl")
							default:
								wantBad = true
							}
						}
						got, reason := AuthDirFor(e)
						if got != wantAuth || (reason != "") != wantBad {
							t.Errorf("AuthDirFor(%+v) = %q, %q; want %q, bad=%v", e, got, reason, wantAuth, wantBad)
						}
					}
				}
			}
		}
	}
}

func TestMacOSKeepsUnnamedSwapDataAndAuthStoreInDifferentTrees(t *testing.T) {
	e := Env{GOOS: "darwin", Home: "/h"}
	auth, _ := AuthDirFor(e)
	if DataDirFor(e) == auth {
		t.Fatalf("data and auth dirs unexpectedly coincide: %q", auth)
	}
}
