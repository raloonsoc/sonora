package source

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestSafeName_IsAlwaysOnePathElement(t *testing.T) {
	tests := map[string]string{
		"aespa":             "aespa",
		"AC/DC":             "AC_DC",
		"..":                "Unknown",
		"../../etc":         "_.._etc",
		"":                  "Unknown",
		".hidden":           "hidden",
		"What?\x00\n":       "What_",
		"에스파":               "에스파",
		"Trailing dots... ": "Trailing dots",
	}
	for input, want := range tests {
		if got := safeName(input); got != want {
			t.Errorf("safeName(%q) = %q, want %q", input, got, want)
		}
	}

	long := safeName(strings.Repeat("에", 200))
	if len(long) > maxNameBytes || strings.ContainsRune(long, '\uFFFD') || filepath.Base(long) != long {
		t.Errorf("long name was not cut on a character boundary: %q", long)
	}
}

func TestNewClient_RejectsUnusableURLs(t *testing.T) {
	for _, raw := range []string{"", "localhost:8080", "ftp://host", "/path"} {
		if _, err := NewClient(raw, ""); err == nil {
			t.Errorf("NewClient(%q) succeeded, want an error", raw)
		}
	}
}
