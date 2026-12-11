package config

import (
	"path/filepath"
	"testing"
)

func TestConfigPathResolvesFromXDGThenHome(t *testing.T) {
	cases := []struct {
		name, xdg, home, want string
	}{
		{"xdg wins", "/x", "/h", filepath.Join("/x", "marginctl", "config.toml")},
		{"home fallback", "", "/h", filepath.Join("/h", ".config", "marginctl", "config.toml")},
		{"nothing", "", "", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("XDG_CONFIG_HOME", c.xdg)
			t.Setenv("HOME", c.home)
			t.Setenv("USERPROFILE", c.home)
			if got := Path(); got != c.want {
				t.Fatalf("Path() = %q, want %q", got, c.want)
			}
		})
	}
}
