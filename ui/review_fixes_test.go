package ui

import (
	"testing"

	"fyne.io/fyne/v2"
)

// macOS numbers the US A key 0, which is a key, not the absence of one.
func TestTheMacAKeyIsReadByItsPosition(t *testing.T) {
	if got := bindingKeyOn("darwin", fyne.KeyQ, 0x00); got != "a" {
		t.Errorf("the key at the US A position on a Mac is %q, want \"a\"", got)
	}
	if got := bindingKeyOn("linux", fyne.KeyQ, 0); got != "q" {
		t.Errorf("a Linux key with no scancode is %q, want its name", got)
	}
	if got := bindingKeyOn("darwin", fyne.KeyQ, -1); got != "q" {
		t.Errorf("a Mac key with no scancode is %q, want its name", got)
	}
}

func TestAnAddressKeepsTheBracketsItOpened(t *testing.T) {
	for in, want := range map[string]string{
		"https://en.wikipedia.org/wiki/Go_(programming_language)":  "https://en.wikipedia.org/wiki/Go_(programming_language)",
		"https://en.wikipedia.org/wiki/Go_(programming_language).": "https://en.wikipedia.org/wiki/Go_(programming_language)",
		"https://go.dev)":   "https://go.dev",
		"https://go.dev).":  "https://go.dev",
		"https://go.dev/a,": "https://go.dev/a",
		"https://x.y/[a]]":  "https://x.y/[a]",
		"https://go.dev":    "https://go.dev",
	} {
		if got := trimAddress(in); got != want {
			t.Errorf("trimAddress(%q) = %q, want %q", in, got, want)
		}
	}
}
