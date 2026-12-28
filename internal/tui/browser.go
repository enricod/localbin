package tui

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/enricod/localbin/internal/exif"
	"github.com/enricod/localbin/internal/media"
)

// entry è una riga dell'elenco: una sottocartella o un file.
type entry struct {
	name  string
	isDir bool
	image bool
	size  int64
	mod   time.Time
}

// browser è lo stato della navigazione tra le cartelle.
type browser struct {
	dir     string
	entries []entry
	cursor  int
	offset  int // prima riga visibile
	err     error
	marked  map[string]bool // cartelle segnate con Spazio (percorsi assoluti)

	// Dettagli della voce selezionata: quelli rapidi sono calcolati
	// subito, quelli lenti (conteggio ricorsivo, data di scatto) arrivano
	// dopo; gen scarta le risposte relative a una selezione superata.
	gen    int
	quick  []string
	slow   []string
	cancel context.CancelFunc
}

var imageExts = media.NormalizeExtensions(media.DefaultExtensions)

func isImage(name string) bool {
	return imageExts[strings.ToLower(filepath.Ext(name))]
}

// load legge la cartella dir. I file nascosti vengono saltati; le
// cartelle vengono prima dei file.
func (b *browser) load(dir string) {
	b.dir = dir
	b.entries = nil
	b.cursor, b.offset = 0, 0
	des, err := os.ReadDir(dir)
	b.err = err
	for _, de := range des {
		if strings.HasPrefix(de.Name(), ".") {
			continue
		}
		info, err := os.Stat(filepath.Join(dir, de.Name())) // segue i link
		if err != nil {
			continue
		}
		b.entries = append(b.entries, entry{
			name:  de.Name(),
			isDir: info.IsDir(),
			image: !info.IsDir() && isImage(de.Name()),
			size:  info.Size(),
			mod:   info.ModTime(),
		})
	}
	sort.SliceStable(b.entries, func(i, j int) bool {
		a, c := b.entries[i], b.entries[j]
		if a.isDir != c.isDir {
			return a.isDir
		}
		return strings.ToLower(a.name) < strings.ToLower(c.name)
	})
}

// selected restituisce la voce sotto il cursore.
func (b *browser) selected() (entry, bool) {
	if b.cursor < 0 || b.cursor >= len(b.entries) {
		return entry{}, false
	}
	return b.entries[b.cursor], true
}

func (b *browser) selectedPath() string {
	if e, ok := b.selected(); ok {
		return filepath.Join(b.dir, e.name)
	}
	return ""
}

// move sposta il cursore di delta righe, restando nei limiti.
func (b *browser) move(delta int) {
	b.cursor = max(0, min(len(b.entries)-1, b.cursor+delta))
}

// scroll adatta offset perché il cursore sia tra le rows righe visibili.
func (b *browser) scroll(rows int) {
	if rows < 1 {
		return
	}
	if b.cursor < b.offset {
		b.offset = b.cursor
	}
	if b.cursor >= b.offset+rows {
		b.offset = b.cursor - rows + 1
	}
	b.offset = max(0, min(b.offset, max(0, len(b.entries)-rows)))
}

// selectName porta il cursore sulla voce con questo nome, se c'è.
func (b *browser) selectName(name string) {
	for i, e := range b.entries {
		if e.name == name {
			b.cursor = i
			return
		}
	}
}

// markedDirs restituisce le cartelle segnate, in ordine alfabetico.
func (b *browser) markedDirs() []string {
	out := make([]string, 0, len(b.marked))
	for p := range b.marked {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

// quickDetails sono le informazioni che si ottengono senza leggere altro.
func quickDetails(dir string, e entry) []string {
	lines := []string{e.name, ""}
	if e.isDir {
		lines = append(lines, "Cartella")
	} else {
		kind := "File"
		if e.image {
			kind = "Immagine " + strings.ToUpper(strings.TrimPrefix(filepath.Ext(e.name), "."))
		}
		lines = append(lines, kind, "Dimensione: "+media.HumanSize(e.size))
	}
	lines = append(lines, "Modificato: "+e.mod.Format("2006-01-02 15:04"))
	if !e.isDir {
		for _, sc := range sidecarsOf(filepath.Join(dir, e.name)) {
			lines = append(lines, "Sidecar: "+filepath.Base(sc))
		}
	}
	return lines
}

// sidecarsOf elenca i sidecar XMP che accompagnano il file path.
func sidecarsOf(path string) []string {
	stem := strings.TrimSuffix(path, filepath.Ext(path))
	var out []string
	for _, c := range []string{path + ".xmp", path + ".XMP", stem + ".xmp", stem + ".XMP"} {
		if info, err := os.Lstat(c); err == nil && info.Mode().IsRegular() && c != path {
			out = append(out, c)
		}
	}
	return out
}

// slowDetails calcola le informazioni che richiedono tempo: per una
// cartella il conteggio ricorsivo delle immagini, per un'immagine la data
// di scatto letta con exiftool.
func slowDetails(ctx context.Context, path string, e entry) []string {
	if e.isDir {
		return dirSummary(ctx, path)
	}
	if !e.image {
		return nil
	}
	reader := exif.Exiftool{Context: ctx}
	if reader.CheckAvailable() != nil {
		return []string{"Data di scatto: exiftool non installato"}
	}
	dates, err := reader.Dates([]string{path})
	if err != nil {
		return nil
	}
	d, ok := dates[filepath.Clean(path)]
	if !ok {
		return []string{"Data di scatto: non trovata"}
	}
	return []string{fmt.Sprintf("Data di scatto: %s", d.Time.Format("2006-01-02 15:04:05")), "  (da " + d.Tag + ")"}
}

// dirSummary conta ricorsivamente le immagini sotto dir.
func dirSummary(ctx context.Context, dir string) []string {
	var (
		images, sidecars, subdirs int
		bytes                     int64
		byExt                     = map[string]int{}
	)
	filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return filepath.SkipAll
		}
		if err != nil {
			if d != nil && d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			if p != dir {
				subdirs++
			}
			return nil
		}
		ext := strings.ToLower(filepath.Ext(p))
		switch {
		case ext == ".xmp":
			sidecars++
		case imageExts[ext]:
			images++
			byExt[strings.ToUpper(ext[1:])]++
			if info, err := d.Info(); err == nil {
				bytes += info.Size()
			}
		}
		return nil
	})
	if ctx.Err() != nil {
		return nil
	}

	lines := []string{"", fmt.Sprintf("Immagini: %d (%s)", images, media.HumanSize(bytes))}
	exts := make([]string, 0, len(byExt))
	for ext := range byExt {
		exts = append(exts, ext)
	}
	sort.Slice(exts, func(i, j int) bool {
		if byExt[exts[i]] != byExt[exts[j]] {
			return byExt[exts[i]] > byExt[exts[j]]
		}
		return exts[i] < exts[j]
	})
	for _, ext := range exts {
		lines = append(lines, fmt.Sprintf("  %-5s %d", ext, byExt[ext]))
	}
	if sidecars > 0 {
		lines = append(lines, fmt.Sprintf("Sidecar XMP: %d", sidecars))
	}
	lines = append(lines, fmt.Sprintf("Sottocartelle: %d", subdirs))
	return lines
}
