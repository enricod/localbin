// Package media contiene ciò che è comune ai comandi che elaborano foto:
// le estensioni riconosciute come immagini e il calcolo dell'hash.
package media

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"strings"
)

// DefaultExtensions sono le estensioni considerate immagini se non
// ne vengono indicate altre.
var DefaultExtensions = []string{
	".jpg", ".jpeg", ".jxl", ".heic", ".tif", ".tiff", ".png",
	".cr2", ".cr3", ".nef", ".arw", ".raf", ".dng",
	".orf", ".rw2", ".pef", ".srw", ".mos", ".3fr",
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

// ExtensionsOrDefault restituisce exts, o DefaultExtensions se è nil.
func ExtensionsOrDefault(exts map[string]bool) map[string]bool {
	if exts == nil {
		return NormalizeExtensions(DefaultExtensions)
	}
	return exts
}

// HashFile restituisce lo SHA256 esadecimale del contenuto di path.
func HashFile(path string) (string, error) {
	return HashFileContext(context.Background(), path)
}

// HashFileContext è come HashFile, ma smette di leggere se ctx viene
// annullato: utile per interrompere subito anche su file molto grandi.
func HashFileContext(ctx context.Context, path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, ctxReader{ctx, f}); err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

// ctxReader interrompe la lettura quando il contesto viene annullato.
type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

// HumanSize formatta una dimensione in byte in unità binarie (KiB, MiB, ...).
func HumanSize(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}
