package app

import (
	"path/filepath"
	"testing"
)

func TestDataDirResolvesFromXDGThenHomeOnEveryOS(t *testing.T) {
	cases := []struct {
		name, xdg, home, want string
	}{
		{"xdg wins", "/x", "/h", filepath.Join("/x", "marginctl")},
		{"home fallback", "", "/h", filepath.Join("/h", ".local", "share", "marginctl")},
		{"nothing", "", "", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("XDG_DATA_HOME", c.xdg)
			t.Setenv("HOME", c.home)
			t.Setenv("USERPROFILE", c.home)
			if got := dataDir(); got != c.want {
				t.Fatalf("dataDir() = %q, want %q", got, c.want)
			}
		})
	}
}
