package main

import (
	"os"
	"path/filepath"
	"testing"
)

func fakeBinary(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\necho 'k6 v1.0.0 (test)'\n"), 0o700); err != nil { //nolint:gosec // test executable
		t.Fatal(err)
	}
}

func TestFindK6(t *testing.T) {
	dir := t.TempDir()
	fakeBinary(t, filepath.Join(dir, "bin", "k6"))
	other := filepath.Join(dir, "elsewhere", "my-k6")
	fakeBinary(t, other)
	pathDir := filepath.Join(dir, "onpath")
	fakeBinary(t, filepath.Join(pathDir, "k6"))
	t.Setenv("PATH", pathDir)
	t.Chdir(dir)

	resolve := func(p string) string {
		r, err := filepath.EvalSymlinks(p)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}

	tests := []struct {
		name       string
		configured string
		want       string
	}{
		{"default prefers the pinned ./bin/k6 over PATH", "k6", filepath.Join(dir, "bin", "k6")},
		{"explicit K6_BIN is used as given", other, other},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := findK6(tt.configured)
			if err != nil {
				t.Fatal(err)
			}
			if resolve(got) != resolve(tt.want) {
				t.Errorf("findK6(%q) = %q, want %q", tt.configured, got, tt.want)
			}
		})
	}

	t.Run("default falls back to PATH when ./bin/k6 is absent", func(t *testing.T) {
		if err := os.Remove(filepath.Join(dir, "bin", "k6")); err != nil {
			t.Fatal(err)
		}
		got, err := findK6("k6")
		if err != nil {
			t.Fatal(err)
		}
		if resolve(got) != resolve(filepath.Join(pathDir, "k6")) {
			t.Errorf("got %q", got)
		}
	})

	t.Run("missing binary is an error that says how to fix it", func(t *testing.T) {
		if _, err := findK6(filepath.Join(dir, "nope")); err == nil {
			t.Fatal("expected an error")
		}
	})
}

func TestK6VersionOf(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "k6")
	fakeBinary(t, bin)
	if got := k6VersionOf(bin); got != "k6 v1.0.0 (test)" {
		t.Errorf("got %q", got)
	}
	if got := k6VersionOf(filepath.Join(t.TempDir(), "missing")); got != "unknown" {
		t.Errorf("got %q for a missing binary", got)
	}
}
