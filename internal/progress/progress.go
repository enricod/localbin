// Package progress mostra una riga di stato che si aggiorna sul posto,
// per far vedere che un comando lungo sta lavorando.
//
// La riga viene ridisegnata a intervalli regolari con il tempo trascorso,
// quindi si muove anche quando il contatore resta fermo a lungo. Tutti i
// metodi accettano un *Reporter nil e in quel caso non fanno nulla: così
// chi lo usa non deve controllare se l'avanzamento è attivo.
package progress

import (
	"fmt"
	"io"
	"os"
	"sync"
	"time"
)

// maxText è la lunghezza massima del testo, per restare su una sola riga
// anche in un terminale a 80 colonne (il resto serve al tempo trascorso).
const maxText = 64

const clearLine = "\r\033[K"

// Reporter è una riga di stato attiva.
type Reporter struct {
	mu    sync.Mutex
	w     io.Writer
	text  string
	start time.Time
	drawn bool
	stop  chan struct{}
	done  chan struct{}
}

// Start avvia una riga di stato su f, se f è un terminale. Altrimenti
// (output rediretto su file o in una pipe) restituisce nil, e nessuna
// riga di stato sporca l'output.
func Start(f *os.File) *Reporter {
	info, err := f.Stat()
	if err != nil || info.Mode()&os.ModeCharDevice == 0 || os.Getenv("TERM") == "dumb" {
		return nil
	}
	return New(f, 200*time.Millisecond)
}

// New avvia una riga di stato su w, ridisegnata ogni interval.
func New(w io.Writer, interval time.Duration) *Reporter {
	r := &Reporter{w: w, start: time.Now(), stop: make(chan struct{}), done: make(chan struct{})}
	go func() {
		defer close(r.done)
		t := time.NewTicker(interval)
		defer t.Stop()
		for {
			select {
			case <-r.stop:
				return
			case <-t.C:
				r.mu.Lock()
				r.draw()
				r.mu.Unlock()
			}
		}
	}()
	return r
}

// Set cambia il testo della riga di stato.
func (r *Reporter) Set(format string, args ...any) {
	if r == nil {
		return
	}
	text := []rune(fmt.Sprintf(format, args...))
	if len(text) > maxText {
		text = append(text[:maxText-1], '…')
	}
	r.mu.Lock()
	r.text = string(text)
	r.mu.Unlock()
}

// Stop cancella la riga di stato e smette di aggiornarla.
func (r *Reporter) Stop() {
	if r == nil {
		return
	}
	r.mu.Lock()
	select {
	case <-r.stop:
		r.mu.Unlock()
		return
	default:
		close(r.stop)
	}
	r.clear()
	r.text = ""
	r.mu.Unlock()
	<-r.done
}

// Writer restituisce un io.Writer che scrive su w cancellando prima la
// riga di stato, così i messaggi normali non si mescolano con essa.
func (r *Reporter) Writer(w io.Writer) io.Writer {
	if r == nil {
		return w
	}
	return &lineWriter{r: r, w: w}
}

type lineWriter struct {
	r *Reporter
	w io.Writer
}

func (lw *lineWriter) Write(p []byte) (int, error) {
	lw.r.mu.Lock()
	defer lw.r.mu.Unlock()
	lw.r.clear()
	return lw.w.Write(p)
}

// draw e clear vanno chiamati con mu acquisito.
func (r *Reporter) draw() {
	if r.text == "" {
		return
	}
	fmt.Fprintf(r.w, "%s%s  [%s]", clearLine, r.text, elapsed(time.Since(r.start)))
	r.drawn = true
}

func (r *Reporter) clear() {
	if r.drawn {
		io.WriteString(r.w, clearLine)
		r.drawn = false
	}
}

func elapsed(d time.Duration) string {
	s := int(d.Seconds())
	if s < 3600 {
		return fmt.Sprintf("%d:%02d", s/60, s%60)
	}
	return fmt.Sprintf("%d:%02d:%02d", s/3600, s/60%60, s%60)
}

// Sink riceve il testo di avanzamento di un'operazione lunga. *Reporter
// lo scrive sul terminale; un'interfaccia grafica può mostrarlo altrove.
type Sink interface {
	Set(format string, args ...any)
}

type nopSink struct{}

func (nopSink) Set(string, ...any) {}

// OrNop restituisce s, o un Sink che non fa nulla se s è nil.
func OrNop(s Sink) Sink {
	if s == nil {
		return nopSink{}
	}
	return s
}
