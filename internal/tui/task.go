package tui

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"

	"github.com/enricod/localbin/internal/dup"
	"github.com/enricod/localbin/internal/exif"
	"github.com/enricod/localbin/internal/jxl"
	"github.com/enricod/localbin/internal/media"
	"github.com/enricod/localbin/internal/organize"
)

// task è un comando pronto da eseguire in due tempi: una prova che non
// modifica nulla e mostra cosa accadrebbe, e l'esecuzione vera, che parte
// solo dopo la conferma.
type task struct {
	title string
	// preview non modifica nulla. Restituisce true se dopo ha senso
	// chiedere conferma ed eseguire.
	preview func(*taskEnv) (bool, error)
	// question è la domanda di conferma; execute è nil per i comandi
	// che si fermano alla prova.
	question string
	execute  func(*taskEnv) error
	// shorten accorcia i percorsi nelle righe di output, per farle stare
	// nella larghezza dello schermo; nil = righe mostrate come sono.
	shorten *strings.Replacer
}

// shortener costruisce il Replacer che rende i percorsi relativi: i file
// sotto ogni cartella di roots vengono mostrati a partire dal nome che
// le è associato ("" = solo il percorso relativo).
func shortener(roots map[string]string) *strings.Replacer {
	dirs := make([]string, 0, len(roots))
	for d := range roots {
		dirs = append(dirs, d)
	}
	// Le cartelle più profonde prima, così una cartella dentro l'altra
	// viene riconosciuta per prima.
	sort.Slice(dirs, func(i, j int) bool { return len(dirs[i]) > len(dirs[j]) })
	var pairs []string
	for _, d := range dirs {
		name := roots[d]
		if name != "" {
			name += "/"
		}
		pairs = append(pairs, strings.TrimSuffix(d, "/")+"/", name)
	}
	return strings.NewReplacer(pairs...)
}

// commonParent restituisce la cartella più profonda che contiene tutte
// quelle indicate.
func commonParent(dirs []string) string {
	parent := filepath.Dir(dirs[0])
	for _, d := range dirs {
		for parent != "/" && !strings.HasPrefix(d+"/", strings.TrimSuffix(parent, "/")+"/") {
			parent = filepath.Dir(parent)
		}
	}
	return parent
}

// taskEnv è ciò che un comando in esecuzione ha a disposizione.
type taskEnv struct {
	ctx context.Context
	out *output
}

func (e *taskEnv) printf(format string, args ...any) {
	fmt.Fprintf(e.out, format, args...)
}

// output raccoglie le righe scritte da un comando e il suo avanzamento.
// È scritto dal goroutine del comando e letto dall'interfaccia.
type output struct {
	mu      sync.Mutex
	lines   []string
	partial string
	status  string
}

// Write implementa io.Writer, dividendo il testo in righe.
func (o *output) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	parts := strings.Split(o.partial+string(p), "\n")
	o.partial = parts[len(parts)-1]
	o.lines = append(o.lines, parts[:len(parts)-1]...)
	return len(p), nil
}

// Set implementa progress.Sink.
func (o *output) Set(format string, args ...any) {
	s := fmt.Sprintf(format, args...)
	o.mu.Lock()
	o.status = s
	o.mu.Unlock()
}

// take restituisce le righe arrivate dall'ultima chiamata e lo stato.
func (o *output) take() ([]string, string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	lines := o.lines
	o.lines = nil
	return lines, o.status
}

// cachedReader evita di rileggere con exiftool, nell'esecuzione vera, le
// date già lette durante la prova.
type cachedReader struct {
	inner exif.Reader
	known map[string]bool
	dates map[string]exif.Date
}

func (c *cachedReader) Dates(paths []string) (map[string]exif.Date, error) {
	var missing []string
	for _, p := range paths {
		if !c.known[p] {
			missing = append(missing, p)
		}
	}
	if len(missing) > 0 {
		got, err := c.inner.Dates(missing)
		if err != nil {
			return nil, err
		}
		for _, p := range missing {
			c.known[p] = true
		}
		for p, d := range got {
			c.dates[p] = d
		}
	}
	return c.dates, nil
}

// splitExts interpreta il campo "Solo estensioni".
func splitExts(s string) map[string]bool {
	return media.NormalizeExtensions(strings.Split(s, ","))
}

func organizeTask(src, dest string, move bool, exts map[string]bool) task {
	verb, question := "Copia", "Copiare davvero i file?"
	if move {
		verb, question = "Sposta", "Spostare davvero i file?"
	}
	cache := &cachedReader{known: map[string]bool{}, dates: map[string]exif.Date{}}

	run := func(env *taskEnv, dryRun bool) (organize.Stats, error) {
		reader := exif.Exiftool{Context: env.ctx, Progress: func(done, total int) {
			env.out.Set("Leggo le date con exiftool: %d/%d", done, total)
		}}
		if err := reader.CheckAvailable(); err != nil {
			return organize.Stats{}, err
		}
		cache.inner = reader
		st, err := organize.Run(organize.Options{
			Source: src, Dest: dest, Move: move, DryRun: dryRun,
			Extensions: exts, Out: env.out, Progress: env.out, Context: env.ctx,
		}, cache)
		if err != nil {
			return st, err
		}
		env.printf("\nImmagini trovate:     %d\n", st.Found)
		env.printf("Organizzate:          %d\n", st.Organized)
		env.printf("Duplicati saltati:    %d\n", st.Duplicates)
		env.printf("Senza data (saltate): %d\n", st.NoDate)
		if st.Sidecars > 0 {
			env.printf("Sidecar XMP spostati: %d\n", st.Sidecars)
		}
		if st.Errors > 0 {
			env.printf("Errori:               %d\n", st.Errors)
			return st, fmt.Errorf("%d file non elaborati", st.Errors)
		}
		return st, nil
	}

	return task{
		title:    fmt.Sprintf("organize · %s %s → %s", verb, src, dest),
		question: question,
		shorten:  shortener(map[string]string{src: "", dest: filepath.Base(dest)}),
		preview: func(env *taskEnv) (bool, error) {
			env.printf("PROVA: nessun file viene modificato.\n\n")
			st, err := run(env, true)
			return st.Found > 0, err
		},
		execute: func(env *taskEnv) error {
			_, err := run(env, false)
			return err
		},
	}
}

func jxlTask(dir string, recursive bool, distance string, del bool) task {
	question := "Convertire davvero i JPEG?"
	if del {
		question = "Convertire i JPEG ed ELIMINARE gli originali?"
	}
	return task{
		title:    "jxl · " + dir,
		question: question,
		shorten:  shortener(map[string]string{dir: ""}),
		preview: func(env *taskEnv) (bool, error) {
			if err := jxl.CheckAvailable(""); err != nil {
				return false, err
			}
			env.out.Set("Cerco i JPEG…")
			files, err := jxl.FindJPEGs(dir, recursive)
			if err != nil {
				return false, err
			}
			todo, skipped, bytes := jxl.Plan(files)
			for _, f := range todo {
				env.printf("%s\n", f)
			}
			env.printf("\nJPEG da convertire: %d (%s)\n", len(todo), media.HumanSize(bytes))
			if skipped > 0 {
				env.printf("Saltati, il .jxl esiste già: %d\n", skipped)
			}
			if distance == "" {
				env.printf("Conversione senza perdita, reversibile con djxl.\n")
			} else {
				env.printf("Conversione con perdita, distanza %s.\n", distance)
			}
			if del && len(todo) > 0 {
				env.printf("ATTENZIONE: i JPEG originali verranno eliminati.\n")
			}
			return len(todo) > 0, nil
		},
		execute: func(env *taskEnv) error {
			st, err := jxl.Run(jxl.Options{
				Dir: dir, Recursive: recursive, Distance: distance, Delete: del,
				Jobs: runtime.NumCPU(), Out: env.out, Err: env.out,
				Progress: env.out, Context: env.ctx,
			})
			if err != nil {
				return err
			}
			env.printf("\nConvertiti: %d (%s → %s)\n", st.Converted,
				media.HumanSize(st.BytesIn), media.HumanSize(st.BytesOut))
			if st.Failed > 0 {
				return fmt.Errorf("%d conversioni fallite", st.Failed)
			}
			return nil
		},
	}
}

func dupTask(dirs []string, prefer string, del bool, exts map[string]bool) task {
	var found dup.Result
	t := task{
		title:   "dup · " + strings.Join(dirs, ", "),
		shorten: shortener(map[string]string{commonParent(dirs): ""}),
		preview: func(env *taskEnv) (bool, error) {
			res, err := dup.Find(dup.Options{
				Dirs: dirs, Prefer: prefer, Extensions: exts,
				Jobs: runtime.NumCPU(), Progress: env.out, Context: env.ctx,
			})
			if err != nil {
				return false, err
			}
			found = res
			for _, e := range res.Errors {
				env.printf("ERRORE: %v\n", e)
			}
			var copies, wasted int64
			for _, g := range res.Groups {
				copies += int64(len(g.Copies()))
				wasted += g.Wasted()
				env.printf("%d file identici · %s\n", len(g.Files), media.HumanSize(g.Size))
				for _, f := range g.Files {
					if f.Keep {
						env.printf("  tieni      %s\n", f.Path)
					} else {
						env.printf("  duplicato  %s\n", f.Path)
					}
				}
				env.printf("\n")
			}
			env.printf("File esaminati:       %d\n", res.Scanned)
			env.printf("Gruppi di duplicati:  %d\n", len(res.Groups))
			env.printf("Copie eliminabili:    %d\n", copies)
			env.printf("Spazio recuperabile:  %s\n", media.HumanSize(wasted))
			if len(res.Errors) > 0 {
				return copies > 0, fmt.Errorf("%d file o cartelle non leggibili", len(res.Errors))
			}
			return copies > 0, nil
		},
	}
	if !del {
		return t
	}
	t.question = "Eliminare davvero i file marcati \"duplicato\"?"
	t.execute = func(env *taskEnv) error {
		var freed int64
		var failed int
		for i, g := range found.Groups {
			if err := env.ctx.Err(); err != nil {
				return err
			}
			env.out.Set("Elimino le copie: gruppo %d/%d", i+1, len(found.Groups))
			removed, err := dup.Remove(g)
			for _, p := range removed {
				env.printf("ELIMINATO: %s\n", p)
			}
			freed += g.Size * int64(len(removed))
			if err != nil {
				env.printf("ERRORE: %v\n", err)
				failed++
			}
		}
		env.printf("\nSpazio liberato: %s\n", media.HumanSize(freed))
		if failed > 0 {
			return fmt.Errorf("%d gruppi con errori", failed)
		}
		return nil
	}
	return t
}

// buildTask valida il modulo e costruisce il comando corrispondente.
func buildTask(f *form, b *browser) (task, error) {
	switch f.command {
	case "organize":
		dest := expandPath(f.text("dest"), b.dir)
		if dest == "" {
			return task{}, errors.New("indica la cartella di destinazione")
		}
		return organizeTask(b.dir, dest, f.bool("move"), splitExts(f.text("ext"))), nil
	case "jxl":
		return jxlTask(b.dir, f.bool("recursive"), f.text("distance"), f.bool("delete")), nil
	case "dup":
		dirs := b.markedDirs()
		if len(dirs) == 0 {
			dirs = []string{b.dir}
		}
		return dupTask(dirs, expandPath(f.text("prefer"), b.dir), f.bool("delete"), splitExts(f.text("ext"))), nil
	}
	return task{}, fmt.Errorf("comando sconosciuto: %s", f.command)
}
