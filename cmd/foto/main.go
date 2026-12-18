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
	"github.com/enricod/localbin/internal/exif"
	"github.com/enricod/localbin/internal/jxl"
	"github.com/enricod/localbin/internal/organize"
)

const usage = `foto — strumenti per la gestione delle fotografie

Uso:
  foto <comando> [opzioni] [argomenti]

Comandi:
  organize   organizza le foto in cartelle ANNO/ANNO-MM-GG per data di scatto
  jxl        converte i JPEG in JPEG XL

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

	reader := exif.Exiftool{}
	if err := reader.CheckAvailable(); err != nil {
		return err
	}

	out := io.Writer(os.Stdout)
	if *logPath != "" {
		f, err := os.Create(*logPath)
		if err != nil {
			return err
		}
		defer f.Close()
		out = io.MultiWriter(os.Stdout, f)
	}

	opts := organize.Options{
		Source:     pos[0],
		Dest:       pos[1],
		Move:       *move,
		DryRun:     *dryRun,
		Extensions: organize.NormalizeExtensions(strings.Split(*ext, ",")),
		Out:        out,
	}
	st, err := organize.Run(opts, reader)
	if err != nil {
		return err
	}

	fmt.Printf("\nFatto.\n")
	fmt.Printf("Immagini trovate:    %d\n", st.Found)
	fmt.Printf("Organizzate:         %d\n", st.Organized)
	fmt.Printf("Duplicati saltati:   %d\n", st.Duplicates)
	fmt.Printf("Senza data (saltate): %d\n", st.NoDate)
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

	st, err := jxl.Run(jxl.Options{
		Dir:       pos[0],
		Recursive: *recursive,
		Distance:  *distance,
		Jobs:      *jobs,
		Delete:    *del,
		Out:       os.Stdout,
		Err:       os.Stderr,
	})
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
