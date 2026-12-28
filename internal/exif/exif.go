// Package exif legge le date di scatto tramite exiftool.
package exif

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"path/filepath"
	"time"
)

// DateTags sono i tag consultati, in ordine di priorità.
var DateTags = []string{
	"DateTimeOriginal",
	"CreateDate",
	"MediaCreateDate",
	"FileModifyDate",
}

// Formato chiesto a exiftool tramite -d: uniforma tutti i tag data
// (niente sottosecondi né fuso orario, che non servono per la data locale).
const (
	exiftoolDateFmt = "%Y-%m-%d %H:%M:%S"
	goDateFmt       = "2006-01-02 15:04:05"
)

// batchSize è il numero di file per invocazione di exiftool: abbastanza
// grande da ammortizzare l'avvio di exiftool, abbastanza piccolo da
// aggiornare spesso l'avanzamento e restare lontani dal limite di
// lunghezza della riga di comando.
const batchSize = 100

// Date è la data di scatto di un file e il tag da cui proviene.
type Date struct {
	Time time.Time
	Tag  string
}

// Reader restituisce le date di scatto per un insieme di file.
// I file senza una data valida sono assenti dalla mappa risultante.
type Reader interface {
	Dates(paths []string) (map[string]Date, error)
}

// Exiftool implementa Reader invocando il comando exiftool.
type Exiftool struct {
	Bin string // percorso dell'eseguibile; default "exiftool"
	// Progress, se non nil, viene chiamata all'inizio e dopo ogni blocco
	// con il numero di file già letti e il totale.
	Progress func(done, total int)
	// Context, se non nil, permette di interrompere la lettura.
	Context context.Context
}

// CheckAvailable verifica che exiftool sia installato.
func (e Exiftool) CheckAvailable() error {
	if _, err := exec.LookPath(e.bin()); err != nil {
		return fmt.Errorf("exiftool non trovato: sudo dnf install perl-Image-ExifTool")
	}
	return nil
}

func (e Exiftool) bin() string {
	if e.Bin == "" {
		return "exiftool"
	}
	return e.Bin
}

// Dates legge le date di tutti i file, a blocchi di batchSize.
func (e Exiftool) Dates(paths []string) (map[string]Date, error) {
	out := make(map[string]Date, len(paths))
	progress := e.Progress
	if progress == nil {
		progress = func(int, int) {}
	}
	ctx := e.Context
	if ctx == nil {
		ctx = context.Background()
	}
	progress(0, len(paths))
	for start := 0; start < len(paths); start += batchSize {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		end := min(start+batchSize, len(paths))
		if err := e.readBatch(ctx, paths[start:end], out); err != nil {
			return nil, err
		}
		progress(end, len(paths))
	}
	return out, nil
}

func (e Exiftool) readBatch(ctx context.Context, paths []string, out map[string]Date) error {
	args := []string{"-json", "-d", exiftoolDateFmt}
	for _, t := range DateTags {
		args = append(args, "-"+t)
	}
	args = append(args, "--")
	args = append(args, paths...)

	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, e.bin(), args...)
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	runErr := cmd.Run()
	if err := ctx.Err(); err != nil {
		return err
	}

	// exiftool esce con codice != 0 anche se un solo file del blocco
	// non è leggibile: usiamo comunque l'output degli altri.
	if stdout.Len() == 0 {
		if runErr != nil {
			return fmt.Errorf("exiftool: %v: %s", runErr, bytes.TrimSpace(stderr.Bytes()))
		}
		return nil
	}

	recs, err := ParseJSON(stdout.Bytes())
	if err != nil {
		return err
	}
	for src, d := range recs {
		out[filepath.Clean(src)] = d
	}
	return nil
}

// ParseJSON interpreta l'output di "exiftool -json -d <fmt>" e restituisce,
// per ogni SourceFile, la prima data valida secondo l'ordine di DateTags.
func ParseJSON(data []byte) (map[string]Date, error) {
	var recs []map[string]any
	if err := json.Unmarshal(data, &recs); err != nil {
		return nil, fmt.Errorf("output exiftool non valido: %w", err)
	}
	out := make(map[string]Date, len(recs))
	for _, r := range recs {
		src, _ := r["SourceFile"].(string)
		if src == "" {
			continue
		}
		for _, tag := range DateTags {
			s, _ := r[tag].(string)
			if t, ok := ParseDate(s); ok {
				out[src] = Date{Time: t, Tag: tag}
				break
			}
		}
	}
	return out, nil
}

// ParseDate interpreta una data nel formato prodotto da exiftool con -d.
// Le date nulle (es. "0000:00:00 00:00:00") vengono rifiutate.
func ParseDate(s string) (time.Time, bool) {
	if s == "" {
		return time.Time{}, false
	}
	t, err := time.Parse(goDateFmt, s)
	if err != nil || t.Year() < 1800 {
		return time.Time{}, false
	}
	return t, true
}
