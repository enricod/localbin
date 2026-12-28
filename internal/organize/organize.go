// Package organize sposta o copia le foto in cartelle ANNO/ANNO-MM-GG
// in base alla data di scatto.
package organize

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/enricod/localbin/internal/exif"
	"github.com/enricod/localbin/internal/media"
	"github.com/enricod/localbin/internal/progress"
)

// Options configura un'esecuzione di Run.
type Options struct {
	Source     string
	Dest       string
	Move       bool            // sposta invece di copiare
	DryRun     bool            // mostra le operazioni senza eseguirle
	Extensions map[string]bool // estensioni minuscole con il punto; nil = media.DefaultExtensions
	Out        io.Writer       // dove scrivere un messaggio per ogni file
	Progress   progress.Sink   // avanzamento; nil = nessuno
	Context    context.Context // per interrompere; nil = mai
}

// Stats riassume l'esito di Run.
type Stats struct {
	Found      int
	Organized  int
	Duplicates int
	NoDate     int
	Errors     int
	Sidecars   int // sidecar XMP spostati insieme alle foto
}

// Run organizza tutte le immagini sotto opts.Source in opts.Dest.
func Run(opts Options, reader exif.Reader) (Stats, error) {
	var st Stats
	prog := progress.OrNop(opts.Progress)
	ctx := opts.Context
	if ctx == nil {
		ctx = context.Background()
	}
	exts := media.ExtensionsOrDefault(opts.Extensions)
	src, err := filepath.Abs(opts.Source)
	if err != nil {
		return st, err
	}
	dest, err := filepath.Abs(opts.Dest)
	if err != nil {
		return st, err
	}

	prog.Set("Cerco le immagini…")
	files, err := collect(ctx, src, dest, exts, func(n int) {
		prog.Set("Cerco le immagini: %d trovate", n)
	})
	if err != nil {
		return st, err
	}
	st.Found = len(files)
	prog.Set("Leggo le date di %d immagini…", len(files))

	dates, err := reader.Dates(files)
	if err != nil {
		return st, err
	}

	o := &organizer{opts: opts, dest: dest, dirs: map[string]*dirIndex{}}
	for i, f := range files {
		if err := ctx.Err(); err != nil {
			st.Sidecars = o.sidecars
			st.Errors += o.sidecarErrors
			return st, err
		}
		prog.Set("Organizzo %d/%d: %s", i+1, len(files), filepath.Base(f))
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
	st.Sidecars = o.sidecars
	st.Errors += o.sidecarErrors
	return st, nil
}

// collect elenca le immagini sotto src. Se dest è una sottocartella di
// src non viene visitata, per non rielaborare i file appena organizzati.
// found viene chiamata a ogni immagine trovata, con il totale finora.
func collect(ctx context.Context, src, dest string, exts map[string]bool, found func(n int)) ([]string, error) {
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
		if err := ctx.Err(); err != nil {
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
			found(len(files))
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

	sidecars      int // sidecar XMP spostati
	sidecarErrors int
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
		msg := fmt.Sprintf("DRY RUN %s: %s -> %s [%s]", action, src, dst, d.Tag)
		return msg + o.moveSidecars(src, dst, idx), outcomeOK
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
	msg := fmt.Sprintf("%s: %s -> %s [%s]", action, src, dst, d.Tag)
	return msg + o.moveSidecars(src, dst, idx), outcomeOK
}

// sidecarExts sono le estensioni dei sidecar XMP cercati accanto alla foto.
var sidecarExts = []string{".xmp", ".XMP"}

// sidecar è un file XMP che accompagna una foto e il percorso che deve
// avere accanto alla foto dopo lo spostamento.
type sidecar struct{ src, dst string }

// findSidecars cerca i sidecar XMP di src nelle due forme in uso:
// "foto.orf.xmp" (darktable) e "foto.xmp" (Lightroom e altri). Il nome di
// arrivo segue quello della foto, anche se questa è stata rinominata.
func findSidecars(src, dst string) []sidecar {
	stem := func(p string) string { return strings.TrimSuffix(p, filepath.Ext(p)) }
	var out []sidecar
	for _, ext := range sidecarExts {
		for _, c := range []sidecar{
			{src + ext, dst + ext},
			{stem(src) + ext, stem(dst) + ext},
		} {
			if info, err := os.Lstat(c.src); err == nil && info.Mode().IsRegular() {
				out = append(out, c)
			}
		}
	}
	return out
}

// moveSidecars, con Move attivo, sposta accanto a dst i sidecar XMP di
// src. Un sidecar non viene spostato se nella cartella di arrivo ne
// esiste già uno con lo stesso nome. Restituisce le righe da aggiungere
// al messaggio della foto (ognuna preceduta da "\n").
func (o *organizer) moveSidecars(src, dst string, idx *dirIndex) string {
	if !o.opts.Move {
		return ""
	}
	var msg strings.Builder
	for _, sc := range findSidecars(src, dst) {
		name := filepath.Base(sc.dst)
		_, err := os.Lstat(sc.dst)
		switch {
		case err == nil || idx.names[name]:
			fmt.Fprintf(&msg, "\nXMP SKIPPED: %s (exists: %s)", sc.src, sc.dst)
		case o.opts.DryRun:
			idx.names[name] = true
			o.sidecars++
			fmt.Fprintf(&msg, "\nDRY RUN MOVE XMP: %s -> %s", sc.src, sc.dst)
		default:
			if err := moveFile(sc.src, sc.dst); err != nil {
				o.sidecarErrors++
				fmt.Fprintf(&msg, "\nERROR: %s: %v", sc.src, err)
				continue
			}
			idx.names[name] = true
			o.sidecars++
			fmt.Fprintf(&msg, "\nMOVE XMP: %s -> %s", sc.src, sc.dst)
		}
	}
	return msg.String()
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
			if srcHash, err = media.HashFile(src); err != nil {
				return "", err
			}
		}
		if e.hash == "" {
			if e.hash, err = media.HashFile(e.content); err != nil {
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
