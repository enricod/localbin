package dup

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func write(t *testing.T, path, content string, mtime time.Time) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, mtime, mtime); err != nil {
		t.Fatal(err)
	}
}

func paths(g Group) []string {
	var out []string
	for _, f := range g.Files {
		out = append(out, f.Path)
	}
	return out
}

var (
	old = time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	new = time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
)

func setup(t *testing.T) string {
	root := t.TempDir()
	write(t, filepath.Join(root, "a", "IMG_0001.jpg"), "foto1", new)
	write(t, filepath.Join(root, "b", "vacanze.JPG"), "foto1", old) // più vecchio: va tenuto
	write(t, filepath.Join(root, "b", "copia.jpg"), "foto1", new)
	write(t, filepath.Join(root, "a", "other.jpg"), "foto2", new) // stessa dimensione, contenuto diverso
	write(t, filepath.Join(root, "a", "note.txt"), "foto1", new)  // estensione ignorata
	write(t, filepath.Join(root, "a", "vuoto1.jpg"), "", new)     // file vuoti ignorati
	write(t, filepath.Join(root, "b", "vuoto2.jpg"), "", new)
	return root
}

func TestFind(t *testing.T) {
	root := setup(t)
	res, err := Find(Options{Dirs: []string{root}, Jobs: 2})
	if err != nil {
		t.Fatal(err)
	}
	if res.Scanned != 6 {
		t.Errorf("Scanned = %d, want 6", res.Scanned)
	}
	if len(res.Groups) != 1 {
		t.Fatalf("gruppi = %+v", res.Groups)
	}
	g := res.Groups[0]
	want := []string{
		filepath.Join(root, "b", "vacanze.JPG"),
		filepath.Join(root, "b", "copia.jpg"), // stessa data: prima il percorso più corto
		filepath.Join(root, "a", "IMG_0001.jpg"),
	}
	if got := paths(g); !slices.Equal(got, want) {
		t.Errorf("files = %v, want %v", got, want)
	}
	if g.Wasted() != 10 {
		t.Errorf("Wasted = %d", g.Wasted())
	}
}

func TestPrefer(t *testing.T) {
	root := setup(t)
	res, err := Find(Options{Dirs: []string{root}, Prefer: filepath.Join(root, "a")})
	if err != nil {
		t.Fatal(err)
	}
	if got := res.Groups[0].Files[0].Path; got != filepath.Join(root, "a", "IMG_0001.jpg") {
		t.Errorf("tenuto %s", got)
	}
}

func TestHardLinksAndOverlappingDirs(t *testing.T) {
	root := t.TempDir()
	a := filepath.Join(root, "a.jpg")
	write(t, a, "x", old)
	if err := os.Link(a, filepath.Join(root, "link.jpg")); err != nil {
		t.Skip("hard link non supportati:", err)
	}
	res, err := Find(Options{Dirs: []string{root, root}})
	if err != nil {
		t.Fatal(err)
	}
	if res.Scanned != 1 || len(res.Groups) != 0 {
		t.Errorf("Scanned=%d gruppi=%v", res.Scanned, res.Groups)
	}
}

func TestRemove(t *testing.T) {
	root := setup(t)
	res, _ := Find(Options{Dirs: []string{root}})
	g := res.Groups[0]
	removed, err := Remove(g)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(removed, paths(g)[1:]) {
		t.Errorf("removed = %v", removed)
	}
	if _, err := os.Stat(g.Files[0].Path); err != nil {
		t.Error("il file da tenere è stato eliminato")
	}
	for _, p := range removed {
		if _, err := os.Stat(p); err == nil {
			t.Errorf("%s non eliminato", p)
		}
	}
}

func TestRemoveRefusesIfKeepChanged(t *testing.T) {
	root := setup(t)
	res, _ := Find(Options{Dirs: []string{root}})
	g := res.Groups[0]
	os.WriteFile(g.Files[0].Path, []byte("cambiato"), 0o644)
	removed, err := Remove(g)
	if err == nil || len(removed) != 0 {
		t.Errorf("removed=%v err=%v", removed, err)
	}
	for _, p := range paths(g) {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("%s eliminato", p)
		}
	}
}
