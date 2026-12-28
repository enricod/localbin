package tui

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/mattn/go-runewidth"

	"github.com/enricod/localbin/internal/media"
)

var (
	styleHeader  = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("15")).Background(lipgloss.Color("62"))
	stylePane    = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(lipgloss.Color("240"))
	styleCursor  = lipgloss.NewStyle().Reverse(true)
	styleDir     = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("12"))
	styleFaint   = lipgloss.NewStyle().Faint(true)
	styleMark    = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("11"))
	styleKey     = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("14"))
	styleErr     = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("9"))
	styleOK      = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("10"))
	styleWarn    = lipgloss.NewStyle().Foreground(lipgloss.Color("11"))
	styleAsk     = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("0")).Background(lipgloss.Color("11"))
	styleTitle   = lipgloss.NewStyle().Bold(true)
	styleRemoved = lipgloss.NewStyle().Foreground(lipgloss.Color("13"))
)

// fit porta s esattamente a w colonne, troncando o riempiendo di spazi.
func fit(s string, w int) string {
	if w <= 0 {
		return ""
	}
	return runewidth.FillRight(runewidth.Truncate(s, w, "…"), w)
}

// fitLeft tronca s a sinistra, tenendo la fine (utile per i percorsi).
func fitLeft(s string, w int) string {
	if runewidth.StringWidth(s) <= w {
		return s
	}
	r := []rune(s)
	for len(r) > 0 && runewidth.StringWidth(string(r))+1 > w {
		r = r[1:]
	}
	return "…" + string(r)
}

// keys formatta la riga dei tasti: coppie tasto, descrizione.
func keys(pairs ...string) string {
	var b strings.Builder
	for i := 0; i+1 < len(pairs); i += 2 {
		if i > 0 {
			b.WriteString(styleFaint.Render(" · "))
		}
		b.WriteString(styleKey.Render(pairs[i]) + " " + pairs[i+1])
	}
	return b.String()
}

func (m *Model) header(text string) string {
	return styleHeader.Render(fit(" foto · "+fitLeft(text, m.width-9), m.width))
}

// Dimensioni dei due pannelli del browser (interne, senza bordo).
func (m *Model) paneSizes() (leftW, rightW, innerH int) {
	outerLeft := max(24, m.width*3/5)
	return outerLeft - 2, max(10, m.width-outerLeft-2), max(1, m.height-5)
}

// listRows è il numero di voci visibili nell'elenco.
func (m *Model) listRows() int {
	_, _, h := m.paneSizes()
	return h
}

func (m *Model) View() string {
	switch m.screen {
	case screenForm:
		return m.viewForm()
	case screenRun:
		return m.viewRun()
	case screenHelp:
		return m.viewHelp()
	case screenPick:
		return m.viewPick()
	}
	return m.viewBrowse()
}

func (m *Model) viewBrowse() string {
	b := &m.br
	leftW, rightW, innerH := m.paneSizes()
	b.scroll(innerH)

	// Elenco.
	var rows []string
	const sizeW = 10
	nameW := leftW - 2 - sizeW
	for i := b.offset; i < len(b.entries) && i < b.offset+innerH; i++ {
		e := b.entries[i]
		mark := "  "
		name, size := e.name, media.HumanSize(e.size)
		if e.isDir {
			name, size = e.name+"/", ""
			if b.marked[filepath.Join(b.dir, e.name)] {
				mark = "● "
			}
		}
		text := fit(name, nameW) + fmt.Sprintf("%*s", sizeW, size)
		switch {
		case i == b.cursor:
			rows = append(rows, styleCursor.Render(mark+text))
		case e.isDir:
			rows = append(rows, styleMark.Render(mark)+styleDir.Render(text))
		case e.image:
			rows = append(rows, mark+text)
		default:
			rows = append(rows, mark+styleFaint.Render(text))
		}
	}
	switch {
	case b.err != nil:
		rows = []string{styleErr.Render(fit(b.err.Error(), leftW))}
	case len(b.entries) == 0:
		rows = []string{styleFaint.Render("  (cartella vuota)")}
	}
	left := stylePane.Width(leftW).Height(innerH).Render(strings.Join(rows, "\n"))

	// Dettagli.
	var det []string
	for i, l := range b.quick {
		l = fit(l, rightW)
		if i == 0 {
			l = styleTitle.Render(l)
		}
		det = append(det, l)
	}
	if b.slow == nil && len(b.quick) > 0 {
		if e, _ := b.selected(); e.isDir || e.image {
			det = append(det, styleFaint.Render("…"))
		}
	}
	for _, l := range b.slow {
		det = append(det, fit(l, rightW))
	}
	if marked := b.markedDirs(); len(marked) > 0 {
		det = append(det, "", styleMark.Render(fit(fmt.Sprintf("● Segnate: %d", len(marked)), rightW)))
		for _, p := range marked {
			det = append(det, fit("  "+fitLeft(p, rightW-2), rightW))
		}
	}
	if len(det) > innerH {
		det = det[:innerH]
	}
	right := stylePane.Width(rightW).Height(innerH).Render(strings.Join(det, "\n"))

	info := fmt.Sprintf(" %d voci", len(b.entries))
	if len(b.entries) > 0 {
		info = fmt.Sprintf(" %d/%d", b.cursor+1, len(b.entries))
	}
	footer := keys("↑↓", "muovi", "⏎", "entra", "⌫", "su", "␣", "segna",
		"o", "organize", "x", "jxl", "d", "dup", "?", "aiuto", "q", "esci")

	return strings.Join([]string{
		m.header(b.dir),
		lipgloss.JoinHorizontal(lipgloss.Top, left, right),
		styleFaint.Render(info),
		" " + footer,
	}, "\n")
}

func (m *Model) viewForm() string {
	f := m.form
	const labelW = 28
	lines := []string{m.header(f.title), ""}
	for i, fl := range f.fields {
		cursor := "  "
		if i == f.cursor {
			cursor = styleKey.Render("▸ ")
		}
		label := fit(fl.label, labelW)
		var value string
		switch fl.kind {
		case fieldInfo:
			label = styleFaint.Render(label)
			value = fitLeft(fl.info, max(10, m.width-labelW-4))
		case fieldBool:
			value = "[ ] no"
			if fl.on {
				value = styleOK.Render("[x] sì")
			}
		case fieldText, fieldDir:
			fl.input.Width = max(10, m.width-labelW-6)
			value = fl.input.View()
			if i != f.cursor && fl.input.Value() == "" {
				value = styleFaint.Render("(vuoto)")
			}
		case fieldButton:
			text := "[ " + fl.label + " ]"
			if i == f.cursor {
				text = styleCursor.Render(text)
			}
			lines = append(lines, "", " "+cursor+text)
			continue
		}
		lines = append(lines, " "+cursor+label+value)
	}
	lines = append(lines, "")
	if hint := f.fields[f.cursor].hint; hint != "" {
		lines = append(lines, styleFaint.MarginLeft(3).Width(max(20, m.width-6)).Render(hint))
	}
	if f.err != "" {
		lines = append(lines, "", "   "+styleErr.Render(f.err))
	}
	lines = append(lines, "", "   "+styleFaint.Render("Prima di modificare qualsiasi file viene mostrata una prova e chiesta conferma."))
	body := strings.Join(lines, "\n")
	pad := max(0, m.height-1-lipgloss.Height(body))
	return body + strings.Repeat("\n", pad) + "\n " +
		keys("↑↓", "campo", "⏎", "sfoglia / cambia / avvia", "esc", "annulla")
}

func (m *Model) setRunContent() {
	r := m.run
	lines := r.lines
	if r.dropped > 0 {
		lines = append([]string{styleFaint.Render(fmt.Sprintf("… %d righe precedenti omesse", r.dropped))}, lines...)
	}
	r.vp.SetContent(strings.Join(lines, "\n"))
	if r.follow {
		r.vp.GotoBottom()
	}
}

func (m *Model) viewRun() string {
	r := m.run
	var status, footer string
	switch r.phase {
	case phasePreview, phaseExecute:
		what := "Prova"
		if r.phase == phaseExecute {
			what = "Esecuzione"
		}
		status = fmt.Sprintf(" %s: %s  [%s]", what, r.status, clock(time.Since(r.start)))
		footer = keys("↑↓ ←→", "scorri", "esc", "interrompi")
		if r.stop {
			status = styleWarn.Render(" Interruzione in corso…")
		}
	case phaseConfirm:
		status = " " + styleAsk.Render(" "+r.task.question+" ")
		footer = keys("s", "sì, esegui", "n", "no, annulla", "↑↓", "scorri la prova")
	case phaseDone:
		style := styleOK
		if r.failed {
			style = styleErr
		}
		status = " " + style.Render(r.note) + styleFaint.Render("  ["+clock(r.took)+"]")
		footer = keys("↑↓ ←→", "scorri", "esc", "torna alle cartelle")
	}
	return strings.Join([]string{
		m.header(r.task.title),
		r.vp.View(),
		runewidth.Truncate(status, m.width, "…"),
		" " + footer,
	}, "\n")
}

func (m *Model) viewHelp() string {
	help := `
  Navigazione
    ↑ ↓  j k        muovi il cursore          PgSu PgGiù  una pagina
    ⏎  →  l         entra nella cartella      Home End    inizio, fine
    ⌫  ←  h         cartella superiore        r           rileggi la cartella

  Selezione
    Spazio          segna o toglie il segno a una cartella
    c               toglie tutti i segni

  Comandi (sulla cartella mostrata)
    o   organize    organizza le foto in ANNO/ANNO-MM-GG; se è segnata una
                    sola cartella, viene proposta come destinazione
    x   jxl         converte i JPEG in JPEG XL
    d   dup         cerca le foto identiche nelle cartelle segnate, o in
                    quella mostrata se non ce ne sono di segnate

  Ogni comando mostra prima una prova che non modifica nulla; i file
  vengono toccati solo dopo aver risposto "s" alla domanda di conferma.
  Durante l'esecuzione Esc interrompe.

  q  esce                                   (un tasto qualsiasi per tornare)
`
	return m.header("aiuto") + "\n" + help
}

// styleLine colora una riga di output in base a come comincia.
func styleLine(l string) string {
	t := strings.TrimLeft(l, " ")
	has := func(prefixes ...string) bool {
		for _, p := range prefixes {
			if strings.HasPrefix(t, p) {
				return true
			}
		}
		return false
	}
	switch {
	case has("ERROR", "ERRORE", "ATTENZIONE"):
		return styleErr.Render(l)
	case has("ELIMINATO"):
		return styleRemoved.Render(l)
	case has("DUPLICATE", "duplicato ", "XMP SKIPPED", "salto "):
		return styleWarn.Render(l)
	case has("tieni "):
		return styleOK.Render(l)
	case has("PROVA", "────"):
		return styleTitle.Render(l)
	}
	return l
}

func clock(d time.Duration) string {
	s := int(d.Seconds())
	return fmt.Sprintf("%d:%02d", s/60, s%60)
}
