// Package jxl converte immagini JPEG in JPEG XL tramite cjxl.
package jxl

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"

	"github.com/enricod/localbin/internal/progress"
)

// Options configura una conversione.
type Options struct {
	Dir       string
	Recursive bool
	Distance  string // "" = ricompressione lossless del JPEG
	Jobs      int
	Delete    bool // elimina il JPEG dopo una conversione riuscita
	Out       io.Writer
	Err       io.Writer
	Bin       string          // percorso di cjxl; default "cjxl"
	Progress  progress.Sink   // avanzamento; nil = nessuno
	Context   context.Context // per interrompere; nil = mai
}

// Stats riassume l'esito di Run.
type Stats struct {
	Converted int
	Skipped   int
	Failed    int
	BytesIn   int64
	BytesOut  int64
}

// CheckAvailable verifica che cjxl sia installato.
func CheckAvailable(bin string) error {
	if bin == "" {
		bin = "cjxl"
	}
	if _, err := exec.LookPath(bin); err != nil {
		return fmt.Errorf("cjxl non trovato: sudo dnf install libjxl-utils")
	}
	return nil
}

// FindJPEGs elenca i file .jpg/.jpeg in dir (e sottocartelle se recursive).
func FindJPEGs(dir string, recursive bool) ([]string, error) {
	var files []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if !recursive && p != dir {
				return filepath.SkipDir
			}
			return nil
		}
		switch strings.ToLower(filepath.Ext(p)) {
		case ".jpg", ".jpeg":
			if d.Type().IsRegular() {
				files = append(files, p)
			}
		}
		return nil
	})
	return files, err
}

// Run converte tutti i JPEG trovati, con opts.Jobs conversioni in parallelo.
func Run(opts Options) (Stats, error) {
	prog := progress.OrNop(opts.Progress)
	ctx := opts.Context
	if ctx == nil {
		ctx = context.Background()
	}
	prog.Set("Cerco i JPEG…")
	files, err := FindJPEGs(opts.Dir, opts.Recursive)
	if err != nil {
		return Stats{}, err
	}
	jobs := max(opts.Jobs, 1)
	done := 0
	// progress va chiamata con mu acquisito.
	progress := func() {
		prog.Set("Converto in JPEG XL: %d/%d fatti", done, len(files))
	}
	progress()

	var (
		mu sync.Mutex
		st Stats
		wg sync.WaitGroup
	)
	work := make(chan string)
	for range jobs {
		wg.Go(func() {
			for src := range work {
				res := convertOne(ctx, src, opts)
				if ctx.Err() != nil && res.err != nil {
					continue // conversione interrotta, non è un errore del file
				}
				mu.Lock()
				res.report(opts, &st)
				done++
				progress()
				mu.Unlock()
			}
		})
	}
	// Più JPEG possono avere lo stesso .jxl di arrivo (foo.jpg e foo.jpeg):
	// solo il primo viene convertito, così due conversioni parallele non
	// scrivono sullo stesso file e con -delete non si perde nessun JPEG.
	owner := make(map[string]string, len(files))
	for _, f := range files {
		if ctx.Err() != nil {
			break
		}
		dst := DestPath(f)
		if first, ok := owner[dst]; ok {
			mu.Lock()
			result{src: f, dst: dst, skipped: true, conflict: first}.report(opts, &st)
			done++
			progress()
			mu.Unlock()
			continue
		}
		owner[dst] = f
		select {
		case work <- f:
		case <-ctx.Done():
		}
	}
	close(work)
	wg.Wait()
	return st, ctx.Err()
}

type result struct {
	src, dst        string
	skipped         bool
	conflict        string // altro JPEG che produce lo stesso dst
	err             error
	sizeIn, sizeOut int64
}

func (r result) report(opts Options, st *Stats) {
	switch {
	case r.skipped && r.conflict != "":
		st.Skipped++
		fmt.Fprintf(opts.Out, "salto (%s usa già %s): %s\n", r.conflict, r.dst, r.src)
	case r.skipped:
		st.Skipped++
		fmt.Fprintf(opts.Out, "salto (esiste): %s\n", r.dst)
	case r.err != nil:
		st.Failed++
		fmt.Fprintf(opts.Err, "ERRORE: %s: %v\n", r.src, r.err)
	default:
		st.Converted++
		st.BytesIn += r.sizeIn
		st.BytesOut += r.sizeOut
		fmt.Fprintf(opts.Out, "%s  %d KB → %d KB (%d%%)\n",
			r.src, r.sizeIn/1024, r.sizeOut/1024, percent(r.sizeOut, r.sizeIn))
	}
}

func percent(a, b int64) int64 {
	if b == 0 {
		return 0
	}
	return a * 100 / b
}

// DestPath restituisce il percorso .jxl corrispondente a src.
func DestPath(src string) string {
	return strings.TrimSuffix(src, filepath.Ext(src)) + ".jxl"
}

func convertOne(ctx context.Context, src string, opts Options) result {
	r := result{src: src, dst: DestPath(src)}
	if _, err := os.Lstat(r.dst); err == nil {
		r.skipped = true
		return r
	}
	info, err := os.Stat(src)
	if err != nil {
		r.err = err
		return r
	}

	bin := opts.Bin
	if bin == "" {
		bin = "cjxl"
	}
	// Metadati (EXIF/XMP) non compressi: con la compressione Brotli
	// exiftool non li legge senza il modulo Perl IO::Compress::Brotli, e
	// "foto organize" ricadrebbe sulla data di modifica del file.
	args := []string{"--compress_boxes=0"}
	if opts.Distance != "" {
		args = append(args, "--lossless_jpeg=0", "-d", opts.Distance)
	}
	args = append(args, "--quiet", "--", src, r.dst)

	var stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		os.Remove(r.dst)
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		r.err = fmt.Errorf("cjxl: %s", msg)
		return r
	}

	if err := os.Chtimes(r.dst, info.ModTime(), info.ModTime()); err != nil {
		r.err = err
		return r
	}
	outInfo, err := os.Stat(r.dst)
	if err != nil {
		r.err = err
		return r
	}
	r.sizeIn, r.sizeOut = info.Size(), outInfo.Size()

	if opts.Delete {
		if err := os.Remove(src); err != nil {
			r.err = fmt.Errorf("convertito ma non eliminato: %w", err)
		}
	}
	return r
}

// Plan divide i JPEG trovati tra quelli che Run convertirebbe e quelli
// che salterebbe (perché il .jxl esiste già o un altro JPEG produce lo
// stesso .jxl). Restituisce anche la dimensione totale dei primi.
func Plan(files []string) (todo []string, skipped int, bytes int64) {
	owner := make(map[string]bool, len(files))
	for _, f := range files {
		dst := DestPath(f)
		if _, err := os.Lstat(dst); err == nil || owner[dst] {
			skipped++
			continue
		}
		owner[dst] = true
		todo = append(todo, f)
		if info, err := os.Stat(f); err == nil {
			bytes += info.Size()
		}
	}
	return todo, skipped, bytes
}
