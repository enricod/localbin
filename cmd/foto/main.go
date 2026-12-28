// Comando foto: piccoli strumenti per la gestione delle fotografie.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/enricod/localbin/internal/cli"
	"github.com/enricod/localbin/internal/dup"
	"github.com/enricod/localbin/internal/exif"
	"github.com/enricod/localbin/internal/jxl"
	"github.com/enricod/localbin/internal/media"
	"github.com/enricod/localbin/internal/organize"
	"github.com/enricod/localbin/internal/progress"
	"github.com/enricod/localbin/internal/tui"
)

const usage = `foto — strumenti per la gestione delle fotografie

Uso:
  foto <comando> [opzioni] [argomenti]

Comandi:
  organize   organizza le foto in cartelle ANNO/ANNO-MM-GG per data di scatto
  jxl        converte i JPEG in JPEG XL
  dup        trova (ed eventualmente elimina) le foto identiche con nomi diversi
  tui        interfaccia a tutto schermo: naviga le cartelle e lancia i comandi

Usa "foto <comando> -h" per le opzioni di un comando.
`

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	if len(args) == 0 {
		fmt.Fprint(os.Stderr, usage)
		return 2
	}
	var err error
	switch args[0] {
	case "organize":
		err = cmdOrganize(args[1:])
	case "dup":
		err = cmdDup(args[1:])
	case "tui":
		err = cmdTUI(args[1:])
	case "jxl":
		err = cmdJXL(args[1:])
	case "-h", "--help", "help":
		fmt.Print(usage)
		return 0
	default:
		fmt.Fprintf(os.Stderr, "comando sconosciuto: %s\n\n%s", args[0], usage)
		return 2
	}
	switch {
	case err == nil:
		return 0
	case errors.Is(err, flag.ErrHelp):
		return 0
	case errors.Is(err, errUsage):
		return 2
	default:
		fmt.Fprintln(os.Stderr, "errore:", err)
		return 1
	}
}

var errUsage = errors.New("uso errato")

// errPartial indica che il comando è terminato ma alcuni file hanno dato errore.
var errPartial = errors.New("alcuni file non sono stati elaborati")

func cmdOrganize(args []string) error {
	fs := flag.NewFlagSet("organize", flag.ContinueOnError)
	fs.Usage = func() {
		fmt.Fprint(fs.Output(), `Uso: foto organize [opzioni] SORGENTE DESTINAZIONE

Organizza le foto di SORGENTE (e sottocartelle) in DESTINAZIONE/ANNO/ANNO-MM-GG
in base alla data di scatto letta con exiftool (DateTimeOriginal, CreateDate,
MediaCreateDate, FileModifyDate). I file già presenti nella cartella di arrivo
con lo stesso contenuto (SHA256) vengono saltati; i nomi in conflitto ricevono
un suffisso _001, _002, ...
Con -move i sidecar XMP (foto.orf.xmp o foto.xmp) seguono la foto, se nella
cartella di arrivo non ce n'è già uno con lo stesso nome.

Opzioni:
`)
		fs.PrintDefaults()
	}
	move := fs.Bool("move", false, "sposta i file invece di copiarli")
	dryRun := fs.Bool("dry-run", false, "mostra cosa verrebbe fatto senza modificare nulla")
	ext := fs.String("ext", "", "elabora solo queste estensioni, separate da virgola (es. ORF,JPG,CR2)")
	logPath := fs.String("log", "organize_photos.log", `file di log ("" per disattivarlo)`)

	pos, err := cli.ParseInterspersed(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 2 {
		fs.Usage()
		return errUsage
	}

	status := progress.Start(os.Stderr)
	defer status.Stop()

	reader := exif.Exiftool{Progress: func(done, total int) {
		status.Set("Leggo le date con exiftool: %d/%d", done, total)
	}}
	if err := reader.CheckAvailable(); err != nil {
		return err
	}

	stdout := status.Writer(os.Stdout)
	out := stdout
	if *logPath != "" {
		f, err := os.Create(*logPath)
		if err != nil {
			return err
		}
		defer f.Close()
		out = io.MultiWriter(stdout, f)
	}

	opts := organize.Options{
		Source:     pos[0],
		Dest:       pos[1],
		Move:       *move,
		DryRun:     *dryRun,
		Extensions: media.NormalizeExtensions(strings.Split(*ext, ",")),
		Out:        out,
		Progress:   status,
	}
	st, err := organize.Run(opts, reader)
	status.Stop()
	if err != nil {
		return err
	}

	fmt.Printf("\nFatto.\n")
	fmt.Printf("Immagini trovate:    %d\n", st.Found)
	fmt.Printf("Organizzate:         %d\n", st.Organized)
	fmt.Printf("Duplicati saltati:   %d\n", st.Duplicates)
	fmt.Printf("Senza data (saltate): %d\n", st.NoDate)
	if st.Sidecars > 0 {
		fmt.Printf("Sidecar XMP spostati: %d\n", st.Sidecars)
	}
	if st.Errors > 0 {
		fmt.Printf("Errori:              %d\n", st.Errors)
	}
	if *logPath != "" {
		abs, _ := filepath.Abs(*logPath)
		fmt.Printf("Log: %s\n", abs)
	}
	if st.Errors > 0 {
		return errPartial
	}
	return nil
}

func cmdJXL(args []string) error {
	fs := flag.NewFlagSet("jxl", flag.ContinueOnError)
	fs.Usage = func() {
		fmt.Fprint(fs.Output(), `Uso: foto jxl [opzioni] DIRECTORY

Converte tutti i JPG/JPEG di DIRECTORY in JPEG XL con cjxl. I file .jxl già
esistenti vengono saltati; la data di modifica viene preservata.

Opzioni:
`)
		fs.PrintDefaults()
	}
	recursive := fs.Bool("r", false, "cerca anche nelle sottodirectory")
	distance := fs.String("d", "", "conversione con perdita a questa distanza (es. 1.0); default: ricompressione lossless")
	jobs := fs.Int("j", runtime.NumCPU(), "conversioni in parallelo")
	del := fs.Bool("delete", false, "elimina il JPEG originale dopo una conversione riuscita")

	pos, err := cli.ParseInterspersed(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		fs.Usage()
		return errUsage
	}
	if info, err := os.Stat(pos[0]); err != nil || !info.IsDir() {
		return fmt.Errorf("directory non trovata: %s", pos[0])
	}
	if err := jxl.CheckAvailable(""); err != nil {
		return err
	}

	status := progress.Start(os.Stderr)
	defer status.Stop()

	st, err := jxl.Run(jxl.Options{
		Dir:       pos[0],
		Recursive: *recursive,
		Distance:  *distance,
		Jobs:      *jobs,
		Delete:    *del,
		Out:       status.Writer(os.Stdout),
		Err:       status.Writer(os.Stderr),
		Progress:  status,
	})
	status.Stop()
	if err != nil {
		return err
	}
	if st.Converted > 0 {
		fmt.Printf("\nConvertiti: %d  (%d MB → %d MB)\n",
			st.Converted, st.BytesIn>>20, st.BytesOut>>20)
	}
	if st.Failed > 0 {
		return fmt.Errorf("%d conversioni fallite", st.Failed)
	}
	return nil
}

func cmdDup(args []string) error {
	fs := flag.NewFlagSet("dup", flag.ContinueOnError)
	fs.Usage = func() {
		fmt.Fprint(fs.Output(), `Uso: foto dup [opzioni] DIRECTORY...

Cerca nelle DIRECTORY indicate (e sottocartelle) le immagini con contenuto
identico (stesso SHA256), anche se hanno nomi diversi, e le elenca a gruppi.

In ogni gruppo si tiene un file: il più vecchio, a parità quello con il
percorso più corto. Con -prefer si tengono invece tutti i file che stanno sotto
la cartella indicata, anche se identici tra loro.
Con -delete gli altri file del gruppo vengono eliminati.

Opzioni:
`)
		fs.PrintDefaults()
	}
	del := fs.Bool("delete", false, "elimina le copie, tenendo un file per gruppo")
	dryRun := fs.Bool("dry-run", false, "con -delete, mostra cosa verrebbe eliminato senza eliminarlo")
	prefer := fs.String("prefer", "", "tieni sempre i file sotto questa cartella (deve essere tra quelle esaminate)")
	ext := fs.String("ext", "", "considera solo queste estensioni, separate da virgola (es. JPG,ORF)")
	jobs := fs.Int("j", runtime.NumCPU(), "file letti in parallelo")

	dirs, err := cli.ParseInterspersed(fs, args)
	if err != nil {
		return err
	}
	if len(dirs) == 0 {
		fs.Usage()
		return errUsage
	}

	status := progress.Start(os.Stderr)
	defer status.Stop()

	res, err := dup.Find(dup.Options{
		Dirs:       dirs,
		Extensions: media.NormalizeExtensions(strings.Split(*ext, ",")),
		Jobs:       *jobs,
		Prefer:     *prefer,
		Progress:   status,
	})
	status.Stop()
	if err != nil {
		return err
	}
	for _, e := range res.Errors {
		fmt.Fprintln(os.Stderr, "ERRORE:", e)
	}

	var copies, wasted, freed int64
	failed := len(res.Errors)
	for _, g := range res.Groups {
		copies += int64(len(g.Copies()))
		wasted += g.Wasted()
		fmt.Printf("%d file identici · %s · sha256 %s\n", len(g.Files), media.HumanSize(g.Size), g.Hash[:12])
		for _, f := range g.Files {
			if f.Keep {
				fmt.Printf("  tieni      %s\n", f.Path)
			} else {
				fmt.Printf("  duplicato  %s\n", f.Path)
			}
		}
		if *del && *dryRun {
			for _, f := range g.Copies() {
				fmt.Printf("  DRY RUN ELIMINA: %s\n", f.Path)
			}
		} else if *del {
			removed, err := dup.Remove(g)
			for _, p := range removed {
				fmt.Printf("  ELIMINATO: %s\n", p)
			}
			freed += g.Size * int64(len(removed))
			if err != nil {
				fmt.Fprintln(os.Stderr, "ERRORE:", err)
				failed++
			}
		}
		fmt.Println()
	}

	fmt.Printf("File esaminati:       %d\n", res.Scanned)
	fmt.Printf("Gruppi di duplicati:  %d\n", len(res.Groups))
	fmt.Printf("Copie eliminabili:    %d\n", copies)
	if *del && !*dryRun {
		fmt.Printf("Spazio liberato:      %s\n", media.HumanSize(freed))
	} else {
		fmt.Printf("Spazio recuperabile:  %s\n", media.HumanSize(wasted))
	}
	if failed > 0 {
		return errPartial
	}
	return nil
}

func cmdTUI(args []string) error {
	fs := flag.NewFlagSet("tui", flag.ContinueOnError)
	fs.Usage = func() {
		fmt.Fprint(fs.Output(), `Uso: foto tui [DIRECTORY]

Apre un'interfaccia a tutto schermo per navigare tra le cartelle, vedere il
contenuto e lanciare organize, jxl e dup. Senza argomento parte dalla
directory corrente. Dentro l'interfaccia, "?" mostra i tasti.
`)
	}
	pos, err := cli.ParseInterspersed(fs, args)
	if err != nil {
		return err
	}
	dir := "."
	switch len(pos) {
	case 0:
	case 1:
		dir = pos[0]
	default:
		fs.Usage()
		return errUsage
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return fmt.Errorf("directory non trovata: %s", dir)
	}
	return tui.Run(dir)
}
