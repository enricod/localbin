package organize

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/enricod/localbin/internal/exif"
)

type fakeReader map[string]time.Time // nome base -> data

func (f fakeReader) Dates(paths []string) (map[string]exif.Date, error) {
	out := map[string]exif.Date{}
	for _, p := range paths {
		if t, ok := f[filepath.Base(p)]; ok {
			out[p] = exif.Date{Time: t, Tag: "DateTimeOriginal"}
		}
	}
	return out, nil
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func exists(path string) bool { _, err := os.Stat(path); return err == nil }

func setup(t *testing.T) (src, dst string, r fakeReader) {
	root := t.TempDir()
	src, dst = filepath.Join(root, "src"), filepath.Join(root, "dst")
	day := time.Date(2023, 5, 1, 10, 0, 0, 0, time.UTC)
	write(t, filepath.Join(src, "a.jpg"), "AAA")
	write(t, filepath.Join(src, "sub", "a.jpg"), "BBB")  // stesso nome, contenuto diverso
	write(t, filepath.Join(src, "sub2", "a.JPG"), "AAA") // duplicato di a.jpg
	write(t, filepath.Join(src, "nodate.png"), "X")
	write(t, filepath.Join(src, "note.txt"), "ignorato")
	write(t, filepath.Join(dst, "2023", "2023-05-01", "old.jpg"), "OLD")
	return src, dst, fakeReader{"a.jpg": day, "a.JPG": day}
}

func TestRunCopy(t *testing.T) {
	src, dst, r := setup(t)
	var log bytes.Buffer
	st, err := Run(Options{Source: src, Dest: dst, Out: &log}, r)
	if err != nil {
		t.Fatal(err)
	}
	want := Stats{Found: 4, Organized: 2, Duplicates: 1, NoDate: 1}
	if st != want {
		t.Errorf("stats = %+v, want %+v\n%s", st, want, log.String())
	}
	day := filepath.Join(dst, "2023", "2023-05-01")
	for _, f := range []string{"a.jpg", "a_001.jpg", "old.jpg"} {
		if !exists(filepath.Join(day, f)) {
			t.Errorf("manca %s\n%s", f, log.String())
		}
	}
	if !exists(filepath.Join(src, "a.jpg")) {
		t.Error("in modalità copia la sorgente deve restare")
	}
}

func TestRunMove(t *testing.T) {
	src, dst, r := setup(t)
	if _, err := Run(Options{Source: src, Dest: dst, Move: true}, r); err != nil {
		t.Fatal(err)
	}
	if exists(filepath.Join(src, "a.jpg")) || exists(filepath.Join(src, "sub", "a.jpg")) {
		t.Error("i file spostati sono ancora nella sorgente")
	}
	if exists(filepath.Join(src, "sub2", "a.JPG")) {
		t.Error("con Move il duplicato deve essere eliminato dalla sorgente")
	}
	day := filepath.Join(dst, "2023", "2023-05-01")
	if got, _ := os.ReadFile(filepath.Join(day, "a.jpg")); string(got) != "AAA" {
		t.Errorf("copia in archivio = %q, want AAA", got)
	}
}

func TestRunMoveDryRunKeepsDuplicate(t *testing.T) {
	src, dst, r := setup(t)
	var log bytes.Buffer
	st, err := Run(Options{Source: src, Dest: dst, Move: true, DryRun: true, Out: &log}, r)
	if err != nil {
		t.Fatal(err)
	}
	if st.Duplicates != 1 {
		t.Errorf("stats = %+v\n%s", st, log.String())
	}
	if !exists(filepath.Join(src, "sub2", "a.JPG")) {
		t.Error("dry run non deve eliminare il duplicato")
	}
}

// Se la cartella di arrivo è un link alla cartella della sorgente, il
// "duplicato" trovato è il file stesso: non va eliminato.
func TestRunMoveNeverDeletesTheSameFile(t *testing.T) {
	root := t.TempDir()
	src, dst := filepath.Join(root, "src"), filepath.Join(root, "dst")
	write(t, filepath.Join(src, "a.jpg"), "AAA")
	if err := os.MkdirAll(filepath.Join(dst, "2023"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(src, filepath.Join(dst, "2023", "2023-05-01")); err != nil {
		t.Fatal(err)
	}
	r := fakeReader{"a.jpg": time.Date(2023, 5, 1, 10, 0, 0, 0, time.UTC)}
	var log bytes.Buffer
	if _, err := Run(Options{Source: src, Dest: dst, Move: true, Out: &log}, r); err != nil {
		t.Fatal(err)
	}
	if !exists(filepath.Join(src, "a.jpg")) {
		t.Errorf("il file è stato eliminato come duplicato di se stesso\n%s", log.String())
	}
}

func TestRunDryRun(t *testing.T) {
	src, dst, r := setup(t)
	var log bytes.Buffer
	st, err := Run(Options{Source: src, Dest: dst, DryRun: true, Out: &log}, r)
	if err != nil {
		t.Fatal(err)
	}
	// Anche in dry run il duplicato tra sorgenti viene riconosciuto.
	if st.Organized != 2 || st.Duplicates != 1 {
		t.Errorf("stats = %+v\n%s", st, log.String())
	}
	if exists(filepath.Join(dst, "2023", "2023-05-01", "a.jpg")) {
		t.Error("dry run non deve copiare")
	}
}

func TestRunInPlaceIsIdempotent(t *testing.T) {
	src, dst, r := setup(t)
	if _, err := Run(Options{Source: src, Dest: dst, Move: true}, r); err != nil {
		t.Fatal(err)
	}
	r["a_001.jpg"] = r["a.jpg"]
	st, err := Run(Options{Source: dst, Dest: dst, Move: true, Extensions: NormalizeExtensions([]string{"jpg"})}, r)
	if err != nil {
		t.Fatal(err)
	}
	if st.Organized != 2 || st.Duplicates != 0 {
		t.Errorf("stats = %+v", st)
	}
}

func TestDestInsideSourceIsSkipped(t *testing.T) {
	src, _, r := setup(t)
	dst := filepath.Join(src, "organized")
	write(t, filepath.Join(dst, "x.jpg"), "Z")
	st, err := Run(Options{Source: src, Dest: dst, DryRun: true}, r)
	if err != nil {
		t.Fatal(err)
	}
	if st.Found != 4 {
		t.Errorf("Found = %d, la destinazione non doveva essere visitata", st.Found)
	}
}

func TestNormalizeExtensions(t *testing.T) {
	got := NormalizeExtensions([]string{"ORF", ".Jpg", " ", ""})
	if len(got) != 2 || !got[".orf"] || !got[".jpg"] {
		t.Errorf("got %v", got)
	}
	if NormalizeExtensions([]string{""}) != nil {
		t.Error("vuoto deve dare nil")
	}
}
