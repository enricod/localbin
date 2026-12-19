package media

import (
	"os"
	"path/filepath"
	"testing"
)

func TestNormalizeExtensions(t *testing.T) {
	got := NormalizeExtensions([]string{"ORF", ".Jpg", " ", ""})
	if len(got) != 2 || !got[".orf"] || !got[".jpg"] {
		t.Errorf("got %v", got)
	}
	if NormalizeExtensions([]string{""}) != nil {
		t.Error("vuoto deve dare nil")
	}
}

func TestHashFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "x")
	os.WriteFile(p, []byte("abc"), 0o644)
	got, err := HashFile(p)
	want := "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"
	if err != nil || got != want {
		t.Errorf("got %s %v", got, err)
	}
}
