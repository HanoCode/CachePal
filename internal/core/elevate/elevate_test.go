package elevate

import (
	"strings"
	"testing"
)

func TestValidateWhitelist(t *testing.T) {
	for _, argv := range [][]string{
		{"DISM", "/Online", "/Cleanup-Image", "/StartComponentCleanup"},
		{"apt-get", "clean"},
		{"journalctl", "--vacuum-time=7d"},
	} {
		if err := Validate(argv); err != nil {
			t.Fatalf("want %v accepted, got %v", argv, err)
		}
	}
	for _, argv := range [][]string{
		{},
		{"rm", "-rf", "/tmp"},
		{"sudo", "apt-get", "clean"},
		{"apt-get", "clean\nrm -rf /"},
	} {
		if err := Validate(argv); err == nil {
			t.Fatalf("want %v rejected", argv)
		}
	}
}

func TestShellQuoteNeutralizesShellMetacharacters(t *testing.T) {
	got := ShellQuote([]string{"apt-get", "clean", "a'b;rm -rf /"})
	want := "'apt-get' 'clean' 'a'\\''b;rm -rf /'"
	if got != want {
		t.Fatalf("shell quote = %q, want %q", got, want)
	}
}

func TestAppleQuoteEscapesBackslashAndQuote(t *testing.T) {
	got := appleQuote(`a\b"c`)
	if !strings.Contains(got, `a\\b`) || !strings.Contains(got, `\"c`) {
		t.Fatalf("apple quote = %q", got)
	}
}
