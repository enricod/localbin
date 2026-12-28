package tui

import (
	"os"
	"path/filepath"
	"sort"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// picker è il dialogo per scegliere una cartella sfogliando. La prima
// riga rappresenta la cartella mostrata, le altre le sue sottocartelle.
type picker struct {
	key    string // campo del modulo da riempire
	label  string
	dir    string
	subs   []string
	cursor int // 0 = la cartella mostrata, i>0 = subs[i-1]
	offset int
	err    error
}

func (p *picker) load(dir string) {
	p.dir = dir
	p.subs = nil
	p.cursor, p.offset = 0, 0
	des, err := os.ReadDir(dir)
	p.err = err
	for _, de := range des {
		if strings.HasPrefix(de.Name(), ".") {
			continue
		}
		if info, err := os.Stat(filepath.Join(dir, de.Name())); err == nil && info.IsDir() {
			p.subs = append(p.subs, de.Name())
		}
	}
	sort.Slice(p.subs, func(i, j int) bool { return strings.ToLower(p.subs[i]) < strings.ToLower(p.subs[j]) })
}

// highlighted è la cartella sotto il cursore.
func (p *picker) highlighted() string {
	if p.cursor == 0 {
		return p.dir
	}
	return filepath.Join(p.dir, p.subs[p.cursor-1])
}

func (p *picker) move(delta int) {
	p.cursor = max(0, min(len(p.subs), p.cursor+delta))
}

// up sale alla cartella superiore, lasciando il cursore su quella da cui
// si arriva.
func (p *picker) up() {
	parent := filepath.Dir(p.dir)
	if parent == p.dir {
		return
	}
	from := filepath.Base(p.dir)
	p.load(parent)
	for i, s := range p.subs {
		if s == from {
			p.cursor = i + 1
		}
	}
}

// existingDir restituisce path se è una cartella, altrimenti la più
// vicina cartella superiore che esiste.
func existingDir(path string) string {
	for {
		if info, err := os.Stat(path); err == nil && info.IsDir() {
			return path
		}
		parent := filepath.Dir(path)
		if parent == path {
			return path
		}
		path = parent
	}
}

// openPicker apre la scelta della cartella per il campo corrente del
// modulo, partendo dal valore già scritto o dalla cartella del browser.
func (m *Model) openPicker() {
	fl := m.form.fields[m.form.cursor]
	start := m.br.dir
	if v := expandPath(strings.TrimSpace(fl.input.Value()), m.br.dir); v != "" {
		start = existingDir(v)
	}
	m.pick = &picker{key: fl.key, label: fl.label}
	m.pick.load(start)
	m.screen = screenPick
}

func (m *Model) pickKey(msg tea.KeyMsg) {
	p := m.pick
	page := max(1, m.pickRows()-1)
	choose := func(dir string) {
		m.form.setText(p.key, dir)
		m.pick, m.screen = nil, screenForm
	}
	switch msg.String() {
	case "esc", "q":
		m.pick, m.screen = nil, screenForm
	case "up", "k":
		p.move(-1)
	case "down", "j":
		p.move(1)
	case "pgup":
		p.move(-page)
	case "pgdown":
		p.move(page)
	case "home", "g":
		p.move(-len(p.subs) - 1)
	case "end", "G":
		p.move(len(p.subs) + 1)
	case "backspace", "left", "h":
		p.up()
	case "~":
		if home, err := os.UserHomeDir(); err == nil {
			p.load(home)
		}
	case "right", "l":
		if p.cursor > 0 {
			p.load(p.highlighted())
		}
	case "enter":
		// Sulla prima riga sceglie la cartella mostrata, sulle altre entra.
		if p.cursor == 0 {
			choose(p.dir)
		} else {
			p.load(p.highlighted())
		}
	case " ":
		choose(p.highlighted())
	}
}

// Dimensioni interne del dialogo.
func (m *Model) pickSize() (w, h int) {
	return max(30, min(76, m.width-6)), max(5, min(20, m.height-6))
}

// pickRows è il numero di righe dell'elenco (il resto è intestazione).
func (m *Model) pickRows() int {
	_, h := m.pickSize()
	return max(1, h-4)
}

func (m *Model) viewPick() string {
	p := m.pick
	w, _ := m.pickSize()
	rows := m.pickRows()

	if p.cursor < p.offset {
		p.offset = p.cursor
	}
	if p.cursor >= p.offset+rows {
		p.offset = p.cursor - rows + 1
	}

	lines := []string{
		styleTitle.Render(fit("Scegli la cartella: "+p.label, w)),
		styleDir.Render(fit(fitLeft(p.dir, w), w)),
		"",
	}
	for i := p.offset; i <= len(p.subs) && i < p.offset+rows; i++ {
		text := "● questa cartella"
		if i > 0 {
			text = "  " + p.subs[i-1] + "/"
		}
		text = fit(text, w)
		switch {
		case i == p.cursor:
			text = styleCursor.Render(text)
		case i == 0:
			text = styleMark.Render(text)
		}
		lines = append(lines, text)
	}
	if p.err != nil {
		lines = append(lines, styleErr.Render(fit(p.err.Error(), w)))
	}
	for len(lines) < rows+3 {
		lines = append(lines, "")
	}
	lines = append(lines, styleFaint.Render(fit("⏎ entra / sceglie · ␣ sceglie l'evidenziata · ⌫ su · ~ home · esc annulla", w)))

	box := stylePane.BorderForeground(lipgloss.Color("62")).Padding(0, 1).Width(w + 2).Render(strings.Join(lines, "\n"))
	return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, box)
}
