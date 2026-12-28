// Package dup trova le immagini con contenuto identico (stesso SHA256),
// anche se hanno nomi diversi.
package dup

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/enricod/localbin/internal/media"
	"github.com/enricod/localbin/internal/progress"
)

// Options configura la ricerca.
type Options struct {
	Dirs       []string
	Extensions map[string]bool // nil = media.DefaultExtensions
	Jobs       int             // hash calcolati in parallelo
	Prefer     string          // se non vuoto, i file sotto questa cartella vengono sempre tenuti
	Progress   progress.Sink   // avanzamento; nil = nessuno
	Context    context.Context // per interrompere; nil = mai
}

// File è un file trovato durante la ricerca.
type File struct {
	Path    string
	Size    int64
	ModTime time.Time
	Keep    bool // da tenere: il primo del gruppo e tutti quelli sotto Options.Prefer
}

// Group è un insieme di file identici. I file da tenere (Keep) vengono
// prima degli altri; Files[0] è sempre da tenere.
type Group struct {
	Hash  string
	Size  int64
	Files []File
}

// Copies restituisce i file del gruppo che si possono eliminare.
func (g Group) Copies() []File {
	var out []File
	for _, f := range g.Files {
		if !f.Keep {
			out = append(out, f)
		}
	}
	return out
}

// Wasted è lo spazio occupato dalle copie che si possono eliminare.
func (g Group) Wasted() int64 { return g.Size * int64(len(g.Copies())) }

// Result è l'esito di Find.
type Result struct {
	Scanned int     // file esaminati
	Groups  []Group // gruppi di duplicati, ordinati per percorso del file tenuto
	Errors  []error // file che non è stato possibile leggere
}

// Find cerca i duplicati in tutte le cartelle indicate (e sottocartelle).
// Calcola l'hash solo dei file che hanno la stessa dimensione di almeno
// un altro file. Più percorsi che puntano allo stesso file (hard link,
// cartelle sovrapposte) vengono contati una volta sola. I percorsi
// restituiti sono quelli reali, con i link simbolici risolti.
func Find(opts Options) (Result, error) {
	var res Result
	prog := progress.OrNop(opts.Progress)
	ctx := opts.Context
	if ctx == nil {
		ctx = context.Background()
	}
	exts := media.ExtensionsOrDefault(opts.Extensions)

	roots := make([]string, 0, len(opts.Dirs))
	for _, dir := range opts.Dirs {
		root, err := resolveDir(dir)
		if err != nil {
			return res, err
		}
		roots = append(roots, root)
	}
	prefer, err := resolvePrefer(opts.Prefer, roots)
	if err != nil {
		return res, err
	}

	prog.Set("Cerco le immagini…")
	files, walkErrs := collect(ctx, roots, exts, func(n int) {
		prog.Set("Cerco le immagini: %d trovate", n)
	})
	res.Scanned = len(files)
	if err := ctx.Err(); err != nil {
		return res, err
	}

	bySize := map[int64][]File{}
	for _, f := range files {
		bySize[f.Size] = append(bySize[f.Size], f)
	}
	var candidates []File
	for size, fs := range bySize {
		if size > 0 && len(fs) > 1 {
			candidates = append(candidates, fs...)
		}
	}

	hashes, hashErrs := hashAll(ctx, candidates, max(opts.Jobs, 1), prog)
	res.Errors = append(walkErrs, hashErrs...)
	if err := ctx.Err(); err != nil {
		return res, err
	}

	byHash := map[string][]File{}
	for _, f := range candidates {
		if h, ok := hashes[f.Path]; ok {
			byHash[h] = append(byHash[h], f)
		}
	}
	for h, fs := range byHash {
		if len(fs) < 2 {
			continue
		}
		slices.SortFunc(fs, func(a, b File) int { return keepOrder(a, b, prefer) })
		for i := range fs {
			fs[i].Keep = i == 0 || (prefer != "" && isWithin(fs[i].Path, prefer))
		}
		res.Groups = append(res.Groups, Group{Hash: h, Size: fs[0].Size, Files: fs})
	}
	slices.SortFunc(res.Groups, func(a, b Group) int { return cmp.Compare(a.Files[0].Path, b.Files[0].Path) })
	return res, nil
}

// resolveDir restituisce il percorso reale e assoluto di una cartella,
// seguendo i link simbolici (che WalkDir non segue sulla radice).
func resolveDir(dir string) (string, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	real, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(real)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("non è una directory: %s", dir)
	}
	return real, nil
}

// resolvePrefer verifica che la cartella preferita esista e abbia a che
// fare con almeno una delle cartelle esaminate: una preferenza che non
// corrisponde a nessun file verrebbe ignorata in silenzio, e con
// l'eliminazione attiva si terrebbe la copia sbagliata.
func resolvePrefer(prefer string, roots []string) (string, error) {
	if prefer == "" {
		return "", nil
	}
	real, err := resolveDir(prefer)
	if err != nil {
		return "", fmt.Errorf("cartella -prefer non valida: %w", err)
	}
	for _, root := range roots {
		if isWithin(real, root) || isWithin(root, real) {
			return real, nil
		}
	}
	return "", fmt.Errorf("la cartella -prefer %s è fuori dalle cartelle esaminate", prefer)
}

// keepOrder ordina i file di un gruppo: prima quelli sotto la cartella
// preferita, poi il più vecchio, poi il percorso più corto.
func keepOrder(a, b File, prefer string) int {
	if prefer != "" {
		ia, ib := isWithin(a.Path, prefer), isWithin(b.Path, prefer)
		if ia != ib {
			if ia {
				return -1
			}
			return 1
		}
	}
	if c := a.ModTime.Compare(b.ModTime); c != 0 {
		return c
	}
	if c := cmp.Compare(len(a.Path), len(b.Path)); c != 0 {
		return c
	}
	return cmp.Compare(a.Path, b.Path)
}

func isWithin(path, dir string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

type fileID struct{ dev, ino uint64 }

// collect elenca le immagini sotto le cartelle indicate. Le cartelle e i
// file che non si riescono a leggere vengono saltati e riportati tra gli
// errori, senza interrompere la ricerca. found viene chiamata a ogni
// immagine trovata, con il totale finora.
func collect(ctx context.Context, roots []string, exts map[string]bool, found func(n int)) ([]File, []error) {
	seen := map[fileID]bool{}
	var files []File
	var errs []error
	for _, root := range roots {
		filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if ctx.Err() != nil {
				return filepath.SkipAll
			}
			if err != nil {
				errs = append(errs, err)
				if d != nil && d.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
			if !d.Type().IsRegular() || !exts[strings.ToLower(filepath.Ext(p))] {
				return nil
			}
			info, err := d.Info()
			if err != nil {
				errs = append(errs, err)
				return nil
			}
			if st, ok := info.Sys().(*syscall.Stat_t); ok {
				id := fileID{uint64(st.Dev), st.Ino}
				if seen[id] {
					return nil
				}
				seen[id] = true
			}
			files = append(files, File{Path: p, Size: info.Size(), ModTime: info.ModTime()})
			found(len(files))
			return nil
		})
	}
	return files, errs
}

func hashAll(ctx context.Context, files []File, jobs int, rep progress.Sink) (map[string]string, []error) {
	var (
		mu     sync.Mutex
		wg     sync.WaitGroup
		hashes = make(map[string]string, len(files))
		errs   []error

		total, done int64 // byte da leggere e già letti
		count       int
	)
	for _, f := range files {
		total += f.Size
	}
	show := func() {
		rep.Set("Confronto i contenuti: %d/%d file, %s di %s",
			count, len(files), media.HumanSize(done), media.HumanSize(total))
	}
	show()
	work := make(chan File)
	for range jobs {
		wg.Go(func() {
			for f := range work {
				if ctx.Err() != nil {
					continue
				}
				h, err := media.HashFileContext(ctx, f.Path)
				mu.Lock()
				if ctx.Err() != nil {
					// interrotto: non è un errore del file
				} else if err != nil {
					errs = append(errs, err)
				} else {
					hashes[f.Path] = h
				}
				count++
				done += f.Size
				show()
				mu.Unlock()
			}
		})
	}
	for _, f := range files {
		if ctx.Err() != nil {
			break
		}
		work <- f
	}
	close(work)
	wg.Wait()
	return hashes, errs
}

// Remove elimina le copie di g, cioè i file non marcati Keep. Prima di
// ogni eliminazione verifica che il file da tenere e la copia abbiano
// ancora lo stesso contenuto e che non siano lo stesso file. Restituisce
// i file eliminati.
func Remove(g Group) ([]string, error) {
	keep := g.Files[0].Path
	h, err := media.HashFile(keep)
	if err != nil {
		return nil, fmt.Errorf("file da tenere non leggibile, gruppo saltato: %w", err)
	}
	if h != g.Hash {
		return nil, fmt.Errorf("%s è cambiato, gruppo saltato", keep)
	}
	var removed []string
	var errs []error
	for _, f := range g.Copies() {
		h, err := media.HashFile(f.Path)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if h != g.Hash {
			errs = append(errs, fmt.Errorf("%s è cambiato, non eliminato", f.Path))
			continue
		}
		if err := removeCopy(f.Path, keep); err != nil {
			errs = append(errs, err)
			continue
		}
		removed = append(removed, f.Path)
	}
	return removed, errors.Join(errs...)
}

// tmpSuffix è aggiunto al nome di una copia mentre viene eliminata.
const tmpSuffix = ".foto-dup-tmp"

// removeCopy elimina path, copia di keep, solo se sono due file distinti.
//
// Lo stesso file può comparire con due percorsi, e in certi casi (una
// condivisione di rete montata due volte) anche con identificativi
// diversi: eliminarne uno eliminerebbe l'unica copia. Per questo la
// copia viene prima rinominata: se a quel punto keep non c'è più, erano
// lo stesso file e la rinomina viene annullata.
func removeCopy(path, keep string) error {
	pi, err := os.Stat(path)
	if err != nil {
		return err
	}
	ki, err := os.Stat(keep)
	if err != nil {
		return err
	}
	if os.SameFile(pi, ki) {
		return fmt.Errorf("%s è lo stesso file di %s, non eliminato", path, keep)
	}

	return renameThenRemove(path, keep)
}

// renameThenRemove elimina path passando da un nome temporaneo, e
// annulla tutto se dopo la rinomina keep non esiste più.
func renameThenRemove(path, keep string) error {
	tmp := path + tmpSuffix
	if _, err := os.Lstat(tmp); err == nil {
		return fmt.Errorf("%s esiste già, %s non eliminato", tmp, path)
	}
	if err := os.Rename(path, tmp); err != nil {
		return err
	}
	if _, err := os.Lstat(keep); err != nil {
		if rerr := os.Rename(tmp, path); rerr != nil {
			return fmt.Errorf("%s era lo stesso file di %s; ripristino fallito, il file è ora %s: %w", path, keep, tmp, rerr)
		}
		return fmt.Errorf("%s è lo stesso file di %s, non eliminato", path, keep)
	}
	return os.Remove(tmp)
}
