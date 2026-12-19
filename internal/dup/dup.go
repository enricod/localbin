// Package dup trova le immagini con contenuto identico (stesso SHA256),
// anche se hanno nomi diversi.
package dup

import (
	"cmp"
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
)

// Options configura la ricerca.
type Options struct {
	Dirs       []string
	Extensions map[string]bool // nil = media.DefaultExtensions
	Jobs       int             // hash calcolati in parallelo
	Prefer     string          // se non vuoto, si tengono di preferenza i file sotto questa cartella
}

// File è un file trovato durante la ricerca.
type File struct {
	Path    string
	Size    int64
	ModTime time.Time
}

// Group è un insieme di file identici. Files[0] è quello da tenere.
type Group struct {
	Hash  string
	Size  int64
	Files []File
}

// Wasted è lo spazio occupato dalle copie in più.
func (g Group) Wasted() int64 { return g.Size * int64(len(g.Files)-1) }

// Result è l'esito di Find.
type Result struct {
	Scanned int     // file esaminati
	Groups  []Group // gruppi di duplicati, ordinati per percorso del file tenuto
	Errors  []error // file che non è stato possibile leggere
}

// Find cerca i duplicati in tutte le cartelle indicate (e sottocartelle).
// Calcola l'hash solo dei file che hanno la stessa dimensione di almeno
// un altro file. Più percorsi che puntano allo stesso file (hard link,
// cartelle sovrapposte) vengono contati una volta sola.
func Find(opts Options) (Result, error) {
	var res Result
	exts := media.ExtensionsOrDefault(opts.Extensions)
	prefer := ""
	if opts.Prefer != "" {
		p, err := filepath.Abs(opts.Prefer)
		if err != nil {
			return res, err
		}
		prefer = p
	}

	files, err := collect(opts.Dirs, exts)
	if err != nil {
		return res, err
	}
	res.Scanned = len(files)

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

	hashes, errs := hashAll(candidates, max(opts.Jobs, 1))
	res.Errors = errs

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
		res.Groups = append(res.Groups, Group{Hash: h, Size: fs[0].Size, Files: fs})
	}
	slices.SortFunc(res.Groups, func(a, b Group) int { return cmp.Compare(a.Files[0].Path, b.Files[0].Path) })
	return res, nil
}

// keepOrder decide quale file tenere: prima quelli sotto la cartella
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

func collect(dirs []string, exts map[string]bool) ([]File, error) {
	seen := map[fileID]bool{}
	var files []File
	for _, dir := range dirs {
		root, err := filepath.Abs(dir)
		if err != nil {
			return nil, err
		}
		if info, err := os.Stat(root); err != nil {
			return nil, err
		} else if !info.IsDir() {
			return nil, fmt.Errorf("non è una directory: %s", dir)
		}
		err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if !d.Type().IsRegular() || !exts[strings.ToLower(filepath.Ext(p))] {
				return nil
			}
			info, err := d.Info()
			if err != nil {
				return err
			}
			if st, ok := info.Sys().(*syscall.Stat_t); ok {
				id := fileID{uint64(st.Dev), st.Ino}
				if seen[id] {
					return nil
				}
				seen[id] = true
			}
			files = append(files, File{Path: p, Size: info.Size(), ModTime: info.ModTime()})
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return files, nil
}

func hashAll(files []File, jobs int) (map[string]string, []error) {
	var (
		mu     sync.Mutex
		wg     sync.WaitGroup
		hashes = make(map[string]string, len(files))
		errs   []error
	)
	work := make(chan string)
	for range jobs {
		wg.Go(func() {
			for p := range work {
				h, err := media.HashFile(p)
				mu.Lock()
				if err != nil {
					errs = append(errs, err)
				} else {
					hashes[p] = h
				}
				mu.Unlock()
			}
		})
	}
	for _, f := range files {
		work <- f.Path
	}
	close(work)
	wg.Wait()
	return hashes, errs
}

// Remove elimina tutte le copie di g tranne Files[0]. Prima di ogni
// eliminazione verifica che il file da tenere esista ancora e che la
// copia abbia ancora lo stesso contenuto. Restituisce i file eliminati.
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
	for _, f := range g.Files[1:] {
		h, err := media.HashFile(f.Path)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if h != g.Hash {
			errs = append(errs, fmt.Errorf("%s è cambiato, non eliminato", f.Path))
			continue
		}
		if err := os.Remove(f.Path); err != nil {
			errs = append(errs, err)
			continue
		}
		removed = append(removed, f.Path)
	}
	return removed, errors.Join(errs...)
}
