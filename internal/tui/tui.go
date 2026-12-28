// Package tui è l'interfaccia a terminale di foto: si naviga tra le
// cartelle, si vede il contenuto e si lanciano organize, jxl e dup.
package tui

import (
	"context"
	"errors"
	"path/filepath"
	"time"

	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
)

type screen int

const (
	screenBrowse screen = iota
	screenForm
	screenRun
	screenHelp
	screenPick
)

type phase int

const (
	phasePreview phase = iota // prova in corso
	phaseConfirm              // prova finita, si attende la conferma
	phaseExecute              // esecuzione vera in corso
	phaseDone
)

// maxLines è il numero massimo di righe di output tenute a schermo.
const maxLines = 5000

// runState è un comando in esecuzione o appena terminato.
type runState struct {
	task    task
	phase   phase
	out     *output
	lines   []string
	dropped int // righe più vecchie scartate
	status  string
	note    string // esito finale
	failed  bool
	cancel  context.CancelFunc
	stop    bool // interruzione richiesta
	start   time.Time
	took    time.Duration
	vp      viewport.Model
	follow  bool // segue le ultime righe
}

func (r *runState) running() bool { return r.phase == phasePreview || r.phase == phaseExecute }

// Model è lo stato dell'interfaccia.
type Model struct {
	width, height int
	screen        screen
	br            browser
	form          *form
	pick          *picker
	run           *runState
}

// Messaggi interni.
type (
	detailTickMsg struct{ gen int }
	detailMsg     struct {
		gen   int
		lines []string
	}
	tickMsg      struct{}
	phaseDoneMsg struct {
		executed bool
		confirm  bool
		err      error
	}
)

// New crea l'interfaccia posizionata sulla cartella dir.
func New(dir string) *Model {
	m := &Model{width: 80, height: 24}
	m.br.marked = map[string]bool{}
	m.br.load(dir)
	return m
}

// Run avvia l'interfaccia a tutto schermo sulla cartella dir.
func Run(dir string) error {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	_, err = tea.NewProgram(New(abs), tea.WithAltScreen()).Run()
	return err
}

func (m *Model) Init() tea.Cmd { return m.selectionChanged() }

func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		if m.run != nil {
			m.resizeRun()
		}
		return m, nil

	case detailTickMsg:
		if msg.gen != m.br.gen {
			return m, nil
		}
		e, ok := m.br.selected()
		if !ok {
			return m, nil
		}
		ctx, cancel := context.WithCancel(context.Background())
		m.br.cancel = cancel
		path, gen := m.br.selectedPath(), msg.gen
		return m, func() tea.Msg { return detailMsg{gen, slowDetails(ctx, path, e)} }

	case detailMsg:
		if msg.gen == m.br.gen {
			m.br.slow = msg.lines
		}
		return m, nil

	case tickMsg:
		if m.run == nil || !m.run.running() {
			return m, nil
		}
		m.syncRun()
		return m, tick()

	case phaseDoneMsg:
		return m, m.phaseDone(msg)

	case tea.KeyMsg:
		if msg.String() == "ctrl+c" && (m.run == nil || !m.run.running()) {
			return m, tea.Quit
		}
		switch m.screen {
		case screenBrowse:
			return m, m.browseKey(msg)
		case screenForm:
			return m, m.formKey(msg)
		case screenPick:
			m.pickKey(msg)
			return m, nil
		case screenRun:
			return m, m.runKey(msg)
		case screenHelp:
			m.screen = screenBrowse
		}
	}
	return m, nil
}

// selectionChanged aggiorna i dettagli rapidi e programma quelli lenti,
// con un breve ritardo per non calcolarli mentre si scorre l'elenco.
func (m *Model) selectionChanged() tea.Cmd {
	b := &m.br
	b.gen++
	if b.cancel != nil {
		b.cancel()
		b.cancel = nil
	}
	b.slow = nil
	e, ok := b.selected()
	if !ok {
		b.quick = nil
		return nil
	}
	b.quick = quickDetails(b.dir, e)
	gen := b.gen
	return tea.Tick(150*time.Millisecond, func(time.Time) tea.Msg { return detailTickMsg{gen} })
}

func (m *Model) chdir(dir, selectName string) tea.Cmd {
	m.br.load(dir)
	if selectName != "" {
		m.br.selectName(selectName)
	}
	return m.selectionChanged()
}

func (m *Model) browseKey(msg tea.KeyMsg) tea.Cmd {
	b := &m.br
	page := max(1, m.listRows()-1)
	switch msg.String() {
	case "q":
		return tea.Quit
	case "?":
		m.screen = screenHelp
		return nil
	case "up", "k":
		b.move(-1)
	case "down", "j":
		b.move(1)
	case "pgup":
		b.move(-page)
	case "pgdown":
		b.move(page)
	case "home", "g":
		b.move(-len(b.entries))
	case "end", "G":
		b.move(len(b.entries))
	case "enter", "right", "l":
		if e, ok := b.selected(); ok && e.isDir {
			return m.chdir(filepath.Join(b.dir, e.name), "")
		}
		return nil
	case "backspace", "left", "h":
		if parent := filepath.Dir(b.dir); parent != b.dir {
			return m.chdir(parent, filepath.Base(b.dir))
		}
		return nil
	case "r":
		name := ""
		if e, ok := b.selected(); ok {
			name = e.name
		}
		return m.chdir(b.dir, name)
	case " ":
		if e, ok := b.selected(); ok && e.isDir {
			p := filepath.Join(b.dir, e.name)
			if b.marked[p] {
				delete(b.marked, p)
			} else {
				b.marked[p] = true
			}
			b.move(1)
		}
	case "c":
		clear(b.marked)
		return nil
	case "o":
		m.form, m.screen = organizeForm(b), screenForm
		return nil
	case "x":
		m.form, m.screen = jxlForm(b), screenForm
		return nil
	case "d":
		m.form, m.screen = dupForm(b), screenForm
		return nil
	default:
		return nil
	}
	return m.selectionChanged()
}

func (m *Model) formKey(msg tea.KeyMsg) tea.Cmd {
	action, cmd := m.form.update(msg)
	switch action {
	case formCancel:
		m.form, m.screen = nil, screenBrowse
	case formPick:
		m.openPicker()
		return nil
	case formSubmit:
		t, err := buildTask(m.form, &m.br)
		if err != nil {
			m.form.err = err.Error()
			return nil
		}
		m.form = nil
		return m.startTask(t)
	}
	return cmd
}

func tick() tea.Cmd {
	return tea.Tick(100*time.Millisecond, func(time.Time) tea.Msg { return tickMsg{} })
}

func (m *Model) startTask(t task) tea.Cmd {
	m.run = &runState{task: t, out: &output{}, follow: true}
	m.screen = screenRun
	m.resizeRun()
	return m.startPhase(phasePreview)
}

// startPhase avvia la prova o l'esecuzione vera in un goroutine.
func (m *Model) startPhase(p phase) tea.Cmd {
	r := m.run
	ctx, cancel := context.WithCancel(context.Background())
	r.phase, r.cancel, r.stop, r.start = p, cancel, false, time.Now()
	r.status = ""
	env := &taskEnv{ctx: ctx, out: r.out}
	work := func() tea.Msg {
		if p == phaseExecute {
			return phaseDoneMsg{executed: true, err: r.task.execute(env)}
		}
		confirm, err := r.task.preview(env)
		return phaseDoneMsg{confirm: confirm, err: err}
	}
	return tea.Batch(work, tick())
}

func (m *Model) phaseDone(msg phaseDoneMsg) tea.Cmd {
	r := m.run
	if r == nil {
		return nil
	}
	if r.cancel != nil {
		r.cancel()
	}
	r.took = time.Since(r.start)
	m.syncRun()
	r.status = ""
	switch {
	case errors.Is(msg.err, context.Canceled):
		r.phase, r.note, r.failed = phaseDone, "Interrotto.", true
	case msg.err != nil:
		r.phase, r.note, r.failed = phaseDone, "Errore: "+msg.err.Error(), true
	case !msg.executed && msg.confirm && r.task.execute != nil:
		r.phase = phaseConfirm
	case msg.executed:
		r.phase, r.note = phaseDone, "Fatto."
	default:
		r.phase, r.note = phaseDone, "Fatto. Nessun file è stato modificato."
	}
	return nil
}

func (m *Model) runKey(msg tea.KeyMsg) tea.Cmd {
	r := m.run
	key := msg.String()
	switch r.phase {
	case phasePreview, phaseExecute:
		if key == "esc" || key == "ctrl+c" {
			r.stop = true
			r.cancel()
			return nil
		}
	case phaseConfirm:
		switch key {
		case "s", "y":
			r.out.Write([]byte("\n──────── ESECUZIONE ────────\n\n"))
			r.follow = true
			return m.startPhase(phaseExecute)
		case "n", "esc":
			r.phase, r.note = phaseDone, "Annullato. Nessun file è stato modificato."
			return nil
		}
	case phaseDone:
		switch key {
		case "esc", "enter", "q", "backspace":
			m.run, m.screen = nil, screenBrowse
			name := ""
			if e, ok := m.br.selected(); ok {
				name = e.name
			}
			return m.chdir(m.br.dir, name)
		}
	}
	// Gli altri tasti scorrono l'output.
	var cmd tea.Cmd
	r.vp, cmd = r.vp.Update(msg)
	r.follow = r.vp.AtBottom()
	return cmd
}

// syncRun porta a schermo le righe scritte dal comando dall'ultima volta.
func (m *Model) syncRun() {
	r := m.run
	lines, status := r.out.take()
	r.status = status
	if len(lines) == 0 {
		return
	}
	for _, l := range lines {
		if r.task.shorten != nil {
			l = r.task.shorten.Replace(l)
		}
		r.lines = append(r.lines, styleLine(l))
	}
	if extra := len(r.lines) - maxLines; extra > 0 {
		r.lines = r.lines[extra:]
		r.dropped += extra
	}
	m.setRunContent()
}

func (m *Model) resizeRun() {
	r := m.run
	w, h := max(20, m.width), max(3, m.height-3)
	if r.vp.Width == 0 {
		r.vp = viewport.New(w, h)
	} else {
		r.vp.Width, r.vp.Height = w, h
	}
	m.setRunContent()
}
