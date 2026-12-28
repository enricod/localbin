package jxl

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/jpeg"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestDestPath(t *testing.T) {
	if got := DestPath("/a/b.c/IMG.JPEG"); got != "/a/b.c/IMG.jxl" {
		t.Errorf("got %s", got)
	}
}

func writeJPEG(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := jpeg.Encode(f, image.NewRGBA(image.Rect(0, 0, 16, 16)), nil); err != nil {
		t.Fatal(err)
	}
}

func TestFindJPEGs(t *testing.T) {
	dir := t.TempDir()
	writeJPEG(t, filepath.Join(dir, "a.jpg"))
	writeJPEG(t, filepath.Join(dir, "b.JPEG"))
	writeJPEG(t, filepath.Join(dir, "sub", "c.jpg"))
	os.WriteFile(filepath.Join(dir, "d.png"), nil, 0o644)

	flat, _ := FindJPEGs(dir, false)
	rec, _ := FindJPEGs(dir, true)
	if len(flat) != 2 || len(rec) != 3 {
		t.Errorf("flat=%v rec=%v", flat, rec)
	}
}

func TestRunWithCjxl(t *testing.T) {
	if _, err := exec.LookPath("cjxl"); err != nil {
		t.Skip("cjxl non installato")
	}
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a.jpg"), filepath.Join(dir, "b.jpg")
	writeJPEG(t, a)
	writeJPEG(t, b)
	old := time.Date(2020, 1, 2, 3, 4, 5, 0, time.Local)
	os.Chtimes(a, old, old)
	os.WriteFile(filepath.Join(dir, "b.jxl"), []byte("esistente"), 0o644)

	var out, errb bytes.Buffer
	st, err := Run(Options{Dir: dir, Jobs: 2, Delete: true, Out: &out, Err: &errb})
	if err != nil {
		t.Fatal(err)
	}
	if st.Converted != 1 || st.Skipped != 1 || st.Failed != 0 {
		t.Fatalf("stats=%+v\nout=%s\nerr=%s", st, out.String(), errb.String())
	}
	info, err := os.Stat(filepath.Join(dir, "a.jxl"))
	if err != nil {
		t.Fatal(err)
	}
	if !info.ModTime().Equal(old) {
		t.Errorf("mtime = %v, want %v", info.ModTime(), old)
	}
	if _, err := os.Stat(a); err == nil {
		t.Error("con Delete il JPEG doveva essere eliminato")
	}
	if _, err := os.Stat(b); err != nil {
		t.Error("il JPEG saltato non deve essere eliminato")
	}
}

func TestExifReadableAfterConversion(t *testing.T) {
	for _, bin := range []string{"cjxl", "exiftool"} {
		if _, err := exec.LookPath(bin); err != nil {
			t.Skip(bin + " non installato")
		}
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "a.jpg")
	writeJPEG(t, src)
	if out, err := exec.Command("exiftool", "-q", "-overwrite_original",
		"-DateTimeOriginal=2023:05:01 10:00:00", src).CombinedOutput(); err != nil {
		t.Fatalf("exiftool: %v %s", err, out)
	}
	var buf bytes.Buffer
	if st, _ := Run(Options{Dir: dir, Jobs: 1, Out: &buf, Err: &buf}); st.Converted != 1 {
		t.Fatalf("conversione fallita: %s", buf.String())
	}
	out, err := exec.Command("exiftool", "-s3", "-DateTimeOriginal", filepath.Join(dir, "a.jxl")).Output()
	if err != nil || string(bytes.TrimSpace(out)) != "2023:05:01 10:00:00" {
		t.Errorf("DateTimeOriginal nel JXL = %q (err %v)", out, err)
	}
}

// fakeCjxl crea uno script che si comporta come cjxl (copia src in dst)
// dopo una pausa, così due conversioni concorrenti si sovrappongono.
func fakeCjxl(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "cjxl")
	script := "#!/bin/sh\nfor a; do :; done\nsleep 0.2\nshift $(($# - 2))\ncp \"$1\" \"$2\"\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return bin
}

// foo.jpg e foo.jpeg producono entrambi foo.jxl: uno solo deve essere
// convertito, e l'altro non deve essere eliminato.
func TestRunSameDestination(t *testing.T) {
	dir := t.TempDir()
	jpeg1, jpeg2 := filepath.Join(dir, "foo.jpeg"), filepath.Join(dir, "foo.jpg")
	writeJPEG(t, jpeg1)
	writeJPEG(t, jpeg2)

	var out, errb bytes.Buffer
	st, err := Run(Options{Dir: dir, Jobs: 4, Delete: true, Out: &out, Err: &errb, Bin: fakeCjxl(t)})
	if err != nil {
		t.Fatal(err)
	}
	if st.Converted != 1 || st.Skipped != 1 || st.Failed != 0 {
		t.Fatalf("stats=%+v\nout=%s\nerr=%s", st, out.String(), errb.String())
	}
	if _, err := os.Stat(filepath.Join(dir, "foo.jxl")); err != nil {
		t.Error("foo.jxl mancante")
	}
	left := 0
	for _, p := range []string{jpeg1, jpeg2} {
		if _, err := os.Stat(p); err == nil {
			left++
		}
	}
	if left != 1 {
		t.Errorf("JPEG rimasti = %d, want 1\nout=%s", left, out.String())
	}
}

// Un'interruzione ferma le conversioni e non lascia .jxl a metà.
func TestRunCancelled(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{"a.jpg", "b.jpg", "c.jpg"} {
		writeJPEG(t, filepath.Join(dir, n))
	}
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(50*time.Millisecond, cancel) // fakeCjxl impiega 200 ms
	var out, errb bytes.Buffer
	st, err := Run(Options{Dir: dir, Jobs: 1, Delete: true, Out: &out, Err: &errb, Bin: fakeCjxl(t), Context: ctx})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if st.Converted != 0 || st.Failed != 0 {
		t.Errorf("stats = %+v\n%s%s", st, out.String(), errb.String())
	}
	left, _ := filepath.Glob(filepath.Join(dir, "*.jxl"))
	jpgs, _ := filepath.Glob(filepath.Join(dir, "*.jpg"))
	if len(left) != 0 || len(jpgs) != 3 {
		t.Errorf("jxl rimasti = %v, jpg = %v", left, jpgs)
	}
}
