package testenv

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestIsolatePointsEveryUserVariableInsideTempDirAndCleanupRemovesIt(t *testing.T) {
	// t.Setenv records the prior values and restores them when the test ends,
	// so Isolate's overrides do not leak into other tests in this process.
	for _, k := range isolatedVars {
		t.Setenv(k, "sentinel")
	}

	cleanup, err := Isolate()
	if err != nil {
		t.Fatalf("Isolate: %v", err)
	}

	dir := os.Getenv("HOME")
	if dir == "" || dir == "sentinel" {
		t.Fatalf("HOME = %q, want the isolation directory", dir)
	}
	if !strings.HasPrefix(filepath.Base(dir), "marginctl-test-home-") {
		t.Fatalf("isolation dir %q is not the marginctl temp dir", dir)
	}
	if tmp := os.TempDir(); !strings.HasPrefix(dir, tmp) {
		t.Fatalf("isolation dir %q is not inside the temp dir %q", dir, tmp)
	}

	for _, k := range isolatedVars {
		got := os.Getenv(k)
		rel, err := filepath.Rel(dir, got)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
			t.Errorf("%s = %q, want a path inside %q", k, got, dir)
		}
	}

	if _, err := os.Stat(dir); err != nil {
		t.Fatalf("isolation dir should exist before cleanup: %v", err)
	}
	cleanup()
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("isolation dir still present after cleanup (stat err = %v)", err)
	}
}
