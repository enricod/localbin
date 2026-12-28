package dup

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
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

// Una cartella passata tramite link simbolico deve essere esaminata.
func TestSymlinkedRoot(t *testing.T) {
	root := setup(t)
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(root, link); err != nil {
		t.Skip("link simbolici non supportati:", err)
	}
	res, err := Find(Options{Dirs: []string{link}})
	if err != nil {
		t.Fatal(err)
	}
	if res.Scanned != 6 || len(res.Groups) != 1 {
		t.Errorf("Scanned=%d gruppi=%d", res.Scanned, len(res.Groups))
	}
}

// -prefer indicato tramite un link simbolico deve valere lo stesso.
func TestPreferThroughSymlink(t *testing.T) {
	root := setup(t)
	link := filepath.Join(t.TempDir(), "a-link")
	if err := os.Symlink(filepath.Join(root, "a"), link); err != nil {
		t.Skip("link simbolici non supportati:", err)
	}
	res, err := Find(Options{Dirs: []string{root}, Prefer: link})
	if err != nil {
		t.Fatal(err)
	}
	if got := res.Groups[0].Files[0].Path; got != filepath.Join(root, "a", "IMG_0001.jpg") {
		t.Errorf("tenuto %s", got)
	}
}

func TestPreferMustExistAndBeScanned(t *testing.T) {
	root := setup(t)
	if _, err := Find(Options{Dirs: []string{root}, Prefer: filepath.Join(root, "refuso")}); err == nil {
		t.Error("-prefer inesistente deve dare errore")
	}
	if _, err := Find(Options{Dirs: []string{filepath.Join(root, "a")}, Prefer: filepath.Join(root, "b")}); err == nil {
		t.Error("-prefer fuori dalle cartelle esaminate deve dare errore")
	}
	// Una cartella che contiene quelle esaminate va bene.
	if _, err := Find(Options{Dirs: []string{filepath.Join(root, "a")}, Prefer: root}); err != nil {
		t.Errorf("-prefer che contiene la cartella esaminata: %v", err)
	}
}

// Con -prefer tutti i file sotto la cartella preferita vanno tenuti,
// anche se identici tra loro.
func TestPreferKeepsEveryPreferredFile(t *testing.T) {
	root := setup(t)
	res, err := Find(Options{Dirs: []string{root}, Prefer: filepath.Join(root, "b")})
	if err != nil {
		t.Fatal(err)
	}
	g := res.Groups[0]
	var copies []string
	for _, f := range g.Copies() {
		copies = append(copies, f.Path)
	}
	if want := []string{filepath.Join(root, "a", "IMG_0001.jpg")}; !slices.Equal(copies, want) {
		t.Fatalf("eliminabili = %v, want %v", copies, want)
	}
	if g.Wasted() != 5 {
		t.Errorf("Wasted = %d, want 5", g.Wasted())
	}
	removed, err := Remove(g)
	if err != nil || !slices.Equal(removed, copies) {
		t.Fatalf("removed=%v err=%v", removed, err)
	}
	for _, name := range []string{"vacanze.JPG", "copia.jpg"} {
		if _, err := os.Stat(filepath.Join(root, "b", name)); err != nil {
			t.Errorf("%s sotto -prefer è stato eliminato", name)
		}
	}
}

// Una sottocartella illeggibile non deve interrompere la ricerca.
func TestUnreadableDirIsReportedAndSkipped(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root legge tutto")
	}
	root := setup(t)
	locked := filepath.Join(root, "lost+found")
	write(t, filepath.Join(locked, "x.jpg"), "foto1", new)
	os.Chmod(locked, 0)
	t.Cleanup(func() { os.Chmod(locked, 0o755) })

	res, err := Find(Options{Dirs: []string{root}})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Errors) != 1 || len(res.Groups) != 1 || len(res.Groups[0].Files) != 3 {
		t.Errorf("errors=%v gruppi=%+v", res.Errors, res.Groups)
	}
}

// Remove non deve mai eliminare un percorso che è lo stesso file di
// quello da tenere.
func TestRemoveRefusesSameFile(t *testing.T) {
	root := t.TempDir()
	a, b := filepath.Join(root, "a.jpg"), filepath.Join(root, "b.jpg")
	write(t, a, "foto", old)
	if err := os.Link(a, b); err != nil {
		t.Skip("hard link non supportati:", err)
	}
	h := "6187eb884a2243dbed3a648d69e5a1a538be022abc7d72d596fc0b1024fa3dab" // sha256("foto")
	g := Group{Hash: h, Size: 4, Files: []File{{Path: a, Size: 4, Keep: true}, {Path: b, Size: 4}}}
	removed, err := Remove(g)
	if err == nil || len(removed) != 0 || !strings.Contains(err.Error(), "stesso file") {
		t.Errorf("removed=%v err=%v", removed, err)
	}
	for _, p := range []string{a, b} {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("%s eliminato", p)
		}
	}
}

// Se, rinominata la copia, il file da tenere sparisce, erano lo stesso
// file: la rinomina va annullata. Qui lo simuliamo passando lo stesso
// percorso come copia e come file da tenere.
func TestRenameThenRemoveRestoresWhenKeepVanishes(t *testing.T) {
	p := filepath.Join(t.TempDir(), "a.jpg")
	write(t, p, "foto", old)
	err := renameThenRemove(p, p)
	if err == nil || !strings.Contains(err.Error(), "stesso file") {
		t.Fatalf("err = %v", err)
	}
	if got, _ := os.ReadFile(p); string(got) != "foto" {
		t.Error("il file non è stato ripristinato")
	}
	if _, err := os.Lstat(p + tmpSuffix); err == nil {
		t.Error("è rimasto il file temporaneo")
	}
}

func TestFindCancelled(t *testing.T) {
	root := setup(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Find(Options{Dirs: []string{root}, Context: ctx}); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want context.Canceled", err)
	}
}
