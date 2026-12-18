// Package organize sposta o copia le foto in cartelle ANNO/ANNO-MM-GG
// in base alla data di scatto.
package organize

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/enricod/localbin/internal/exif"
)

// DefaultExtensions sono le estensioni considerate immagini se non
// ne vengono indicate altre.
var DefaultExtensions = []string{
	".jpg", ".jpeg", ".jxl", ".heic", ".tif", ".tiff", ".png",
	".cr2", ".cr3", ".nef", ".arw", ".raf", ".dng",
	".orf", ".rw2", ".pef", ".srw", ".mos", ".3fr",
}

// Options configura un'esecuzione di Run.
type Options struct {
	Source     string
	Dest       string
	Move       bool            // sposta invece di copiare
	DryRun     bool            // mostra le operazioni senza eseguirle
	Extensions map[string]bool // estensioni minuscole con il punto; nil = DefaultExtensions
	Out        io.Writer       // dove scrivere un messaggio per ogni file
}

// Stats riassume l'esito di Run.
type Stats struct {
	Found      int
	Organized  int
	Duplicates int
	NoDate     int
	Errors     int
}

// NormalizeExtensions converte "ORF", ".Jpg" ecc. in un insieme di
// estensioni minuscole con il punto iniziale. Restituisce nil se vuoto.
func NormalizeExtensions(exts []string) map[string]bool {
	out := map[string]bool{}
	for _, e := range exts {
		e = strings.ToLower(strings.TrimSpace(e))
		if e == "" {
			continue
		}
		if !strings.HasPrefix(e, ".") {
			e = "." + e
		}
		out[e] = true
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// Run organizza tutte le immagini sotto opts.Source in opts.Dest.
func Run(opts Options, reader exif.Reader) (Stats, error) {
	var st Stats
	exts := opts.Extensions
	if exts == nil {
		exts = NormalizeExtensions(DefaultExtensions)
	}
	src, err := filepath.Abs(opts.Source)
	if err != nil {
		return st, err
	}
	dest, err := filepath.Abs(opts.Dest)
	if err != nil {
		return st, err
	}

	files, err := collect(src, dest, exts)
	if err != nil {
		return st, err
	}
	st.Found = len(files)

	dates, err := reader.Dates(files)
	if err != nil {
		return st, err
	}

	o := &organizer{opts: opts, dest: dest, dirs: map[string]*dirIndex{}}
	for _, f := range files {
		msg, outcome := o.handle(f, dates)
		if msg != "" && opts.Out != nil {
			fmt.Fprintln(opts.Out, msg)
		}
		switch outcome {
		case outcomeOK:
			st.Organized++
		case outcomeDuplicate:
			st.Duplicates++
		case outcomeNoDate:
			st.NoDate++
		case outcomeError:
			st.Errors++
		}
	}
	return st, nil
}

// collect elenca le immagini sotto src. Se dest è una sottocartella di
// src non viene visitata, per non rielaborare i file appena organizzati.
func collect(src, dest string, exts map[string]bool) ([]string, error) {
	info, err := os.Stat(src)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("non è una directory: %s", src)
	}
	skipDest := dest != src && isWithin(dest, src)

	var files []string
	err = filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if skipDest && p == dest {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type().IsRegular() && exts[strings.ToLower(filepath.Ext(p))] {
			files = append(files, p)
		}
		return nil
	})
	return files, err
}

func isWithin(path, dir string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

type outcome int

const (
	outcomeOK outcome = iota
	outcomeDuplicate
	outcomeNoDate
	outcomeError
)

type organizer struct {
	opts Options
	dest string
	dirs map[string]*dirIndex
}

func (o *organizer) handle(src string, dates map[string]exif.Date) (string, outcome) {
	d, ok := dates[filepath.Clean(src)]
	if !ok {
		return "NO DATE: " + src, outcomeNoDate
	}
	dir := filepath.Join(o.dest, d.Time.Format("2006"), d.Time.Format("2006-01-02"))
	if filepath.Dir(src) == dir {
		return "", outcomeOK // già al suo posto
	}

	idx, err := o.index(dir)
	if err != nil {
		return fmt.Sprintf("ERROR: %s: %v", src, err), outcomeError
	}
	dup, err := idx.findDuplicate(src)
	if err != nil {
		return fmt.Sprintf("ERROR: %s: %v", src, err), outcomeError
	}
	if dup != "" {
		msg := fmt.Sprintf("DUPLICATE: %s -> %s (same SHA256)", src, dup)
		if !o.opts.Move {
			return msg, outcomeDuplicate
		}
		// Con -move la sorgente si svuota: il duplicato è già in archivio.
		if o.opts.DryRun {
			return msg + " [would remove source]", outcomeDuplicate
		}
		if err := removeDuplicate(src, dup); err != nil {
			return fmt.Sprintf("ERROR: %s: %v", src, err), outcomeError
		}
		return msg + " [source removed]", outcomeDuplicate
	}

	dst := idx.uniqueName(filepath.Base(src))
	action := "COPY"
	if o.opts.Move {
		action = "MOVE"
	}

	if o.opts.DryRun {
		idx.add(dst, src)
		return fmt.Sprintf("DRY RUN %s: %s -> %s [%s]", action, src, dst, d.Tag), outcomeOK
	}

	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Sprintf("ERROR: %s: %v", src, err), outcomeError
	}
	if o.opts.Move {
		err = moveFile(src, dst)
	} else {
		err = copyFile(src, dst)
	}
	if err != nil {
		return fmt.Sprintf("ERROR: %s: %v", src, err), outcomeError
	}
	idx.add(dst, dst)
	return fmt.Sprintf("%s: %s -> %s [%s]", action, src, dst, d.Tag), outcomeOK
}

func (o *organizer) index(dir string) (*dirIndex, error) {
	if idx, ok := o.dirs[dir]; ok {
		return idx, nil
	}
	idx, err := loadDirIndex(dir)
	if err != nil {
		return nil, err
	}
	o.dirs[dir] = idx
	return idx, nil
}

// dirIndex tiene traccia dei file di una cartella di destinazione, con
// gli hash calcolati solo quando servono e poi memorizzati.
type dirIndex struct {
	dir     string
	names   map[string]bool
	entries []*entry
}

type entry struct {
	content string // file da leggere per l'hash (in dry run è la sorgente)
	size    int64
	hash    string
}

func loadDirIndex(dir string) (*dirIndex, error) {
	idx := &dirIndex{dir: dir, names: map[string]bool{}}
	des, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return idx, nil
	}
	if err != nil {
		return nil, err
	}
	for _, de := range des {
		idx.names[de.Name()] = true
		if !de.Type().IsRegular() {
			continue
		}
		info, err := de.Info()
		if err != nil {
			return nil, err
		}
		idx.entries = append(idx.entries, &entry{content: filepath.Join(dir, de.Name()), size: info.Size()})
	}
	return idx, nil
}

// findDuplicate restituisce il file della cartella con lo stesso
// contenuto di src, o "" se non c'è. Confronta prima le dimensioni.
func (idx *dirIndex) findDuplicate(src string) (string, error) {
	info, err := os.Stat(src)
	if err != nil {
		return "", err
	}
	var srcHash string
	for _, e := range idx.entries {
		if e.size != info.Size() {
			continue
		}
		if srcHash == "" {
			if srcHash, err = hashFile(src); err != nil {
				return "", err
			}
		}
		if e.hash == "" {
			if e.hash, err = hashFile(e.content); err != nil {
				return "", err
			}
		}
		if e.hash == srcHash {
			return e.content, nil
		}
	}
	return "", nil
}

// uniqueName restituisce un percorso libero nella cartella, aggiungendo
// _001, _002, ... al nome se necessario.
func (idx *dirIndex) uniqueName(name string) string {
	if !idx.names[name] {
		return filepath.Join(idx.dir, name)
	}
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	for i := 1; ; i++ {
		cand := fmt.Sprintf("%s_%03d%s", stem, i, ext)
		if !idx.names[cand] {
			return filepath.Join(idx.dir, cand)
		}
	}
}

func (idx *dirIndex) add(dst, content string) {
	idx.names[filepath.Base(dst)] = true
	var size int64
	if info, err := os.Stat(content); err == nil {
		size = info.Size()
	}
	idx.entries = append(idx.entries, &entry{content: content, size: size})
}

func hashFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

// copyFile copia src in dst (che non deve esistere), preservando
// permessi e data di modifica. In caso di errore dst viene rimosso.
func copyFile(src, dst string) (err error) {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, info.Mode().Perm())
	if err != nil {
		return err
	}
	defer func() {
		if cerr := out.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			os.Remove(dst)
		}
	}()
	if _, err = io.Copy(out, in); err != nil {
		return err
	}
	return os.Chtimes(dst, info.ModTime(), info.ModTime())
}

// removeDuplicate elimina src, che ha lo stesso contenuto di dup. Rifiuta
// se sono lo stesso file (es. tramite un link), altrimenti si perderebbe
// l'unica copia.
func removeDuplicate(src, dup string) error {
	si, err := os.Stat(src)
	if err != nil {
		return err
	}
	di, err := os.Stat(dup)
	if err != nil {
		return err
	}
	if os.SameFile(si, di) {
		return fmt.Errorf("è lo stesso file di %s, non eliminato", dup)
	}
	return os.Remove(src)
}

// moveFile rinomina src in dst; se sono su filesystem diversi copia e
// poi elimina l'originale.
func moveFile(src, dst string) error {
	if _, err := os.Lstat(dst); err == nil {
		return fmt.Errorf("la destinazione esiste: %s", dst)
	}
	err := os.Rename(src, dst)
	if err == nil {
		return nil
	}
	if !errors.Is(err, syscall.EXDEV) {
		return err
	}
	if err := copyFile(src, dst); err != nil {
		return err
	}
	return os.Remove(src)
}
