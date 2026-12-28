package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func exists(path string) bool { _, err := os.Stat(path); return err == nil }

func key(s string) tea.KeyMsg {
	switch s {
	case "enter":
		return tea.KeyMsg{Type: tea.KeyEnter}
	case "esc":
		return tea.KeyMsg{Type: tea.KeyEsc}
	case "backspace":
		return tea.KeyMsg{Type: tea.KeyBackspace}
	case "down":
		return tea.KeyMsg{Type: tea.KeyDown}
	case "up":
		return tea.KeyMsg{Type: tea.KeyUp}
	case " ":
		return tea.KeyMsg{Type: tea.KeySpace}
	}
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)}
}

// drive esegue un comando Bubble Tea e i comandi che ne derivano, come
// farebbe il programma, finché non ce ne sono più. I timer vengono
// eseguiti davvero, quindi un comando in corso viene seguito fino in fondo.
func drive(t *testing.T, m *Model, cmd tea.Cmd) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	queue := []tea.Cmd{cmd}
	for len(queue) > 0 {
		if time.Now().After(deadline) {
			t.Fatal("drive: tempo scaduto")
		}
		c := queue[0]
		queue = queue[1:]
		if c == nil {
			continue
		}
		switch msg := c().(type) {
		case tea.BatchMsg:
			queue = append(queue, msg...)
		case tea.QuitMsg:
			return
		default:
			_, next := m.Update(msg)
			queue = append(queue, next)
		}
	}
}

// press invia i tasti uno alla volta, completando ogni effetto.
func press(t *testing.T, m *Model, keys ...string) {
	t.Helper()
	for _, k := range keys {
		_, cmd := m.Update(key(k))
		drive(t, m, cmd)
	}
}

// typeText scrive in un campo di testo. I comandi restituiti non vengono
// eseguiti: sono solo il lampeggio del cursore, che aspetta mezzo secondo.
func typeText(t *testing.T, m *Model, s string) {
	t.Helper()
	for _, r := range s {
		m.Update(key(string(r)))
	}
}

func outText(m *Model) string { return strings.Join(m.run.lines, "\n") }

func setup(t *testing.T) string {
	root := t.TempDir()
	write(t, filepath.Join(root, "archivio", "a.orf"), "foto1")
	write(t, filepath.Join(root, "import", "copia.orf"), "foto1")
	write(t, filepath.Join(root, "import", "altra.orf"), "foto2")
	write(t, filepath.Join(root, "import", "altra.orf.xmp"), "x")
	write(t, filepath.Join(root, "note.txt"), "x")
	write(t, filepath.Join(root, ".nascosto"), "x")
	return root
}

func TestBrowseNavigation(t *testing.T) {
	root := setup(t)
	m := New(root)
	drive(t, m, m.Init())

	var names []string
	for _, e := range m.br.entries {
		names = append(names, e.name)
	}
	if got := strings.Join(names, ","); got != "archivio,import,note.txt" {
		t.Fatalf("voci = %s", got)
	}

	press(t, m, "down", "enter")
	if m.br.dir != filepath.Join(root, "import") {
		t.Fatalf("dir = %s", m.br.dir)
	}
	// I dettagli di un'immagine segnalano il sidecar.
	if e, _ := m.br.selected(); e.name != "altra.orf" || !e.image {
		t.Fatalf("selezione = %+v", e)
	}
	if got := strings.Join(m.br.quick, "\n"); !strings.Contains(got, "Sidecar: altra.orf.xmp") {
		t.Errorf("dettagli = %q", got)
	}

	// Tornando su, il cursore resta sulla cartella da cui si arriva.
	press(t, m, "backspace")
	if e, _ := m.br.selected(); m.br.dir != root || e.name != "import" {
		t.Errorf("dir=%s selezione=%s", m.br.dir, e.name)
	}
	// I dettagli lenti di una cartella contano le immagini.
	if got := strings.Join(m.br.slow, "\n"); !strings.Contains(got, "Immagini: 2") || !strings.Contains(got, "Sidecar XMP: 1") {
		t.Errorf("riepilogo cartella = %q", got)
	}
	if v := m.View(); !strings.Contains(v, "archivio/") || !strings.Contains(v, "organize") {
		t.Errorf("vista inattesa:\n%s", v)
	}
}

func TestMarkDirs(t *testing.T) {
	root := setup(t)
	m := New(root)
	press(t, m, " ", " ", " ") // archivio, import; note.txt non è una cartella
	if got := m.br.markedDirs(); len(got) != 2 {
		t.Fatalf("segnate = %v", got)
	}
	press(t, m, "c")
	if len(m.br.marked) != 0 {
		t.Error("c deve togliere tutti i segni")
	}
}

// dup senza eliminazione: mostra i gruppi e non chiede conferma.
func TestDupListOnly(t *testing.T) {
	root := setup(t)
	m := New(root)
	press(t, m, "d")
	if m.screen != screenForm {
		t.Fatal("d deve aprire il modulo")
	}
	press(t, m, "up", "enter") // "su" dal primo campo porta al pulsante di avvio
	if m.run.phase != phaseDone || m.run.failed {
		t.Fatalf("fase=%v note=%q\n%s", m.run.phase, m.run.note, outText(m))
	}
	out := outText(m)
	if !strings.Contains(out, "Gruppi di duplicati:  1") || !strings.Contains(out, "copia.orf") {
		t.Errorf("output:\n%s", out)
	}
	press(t, m, "esc")
	if m.screen != screenBrowse || m.run != nil {
		t.Error("Esc deve tornare alle cartelle")
	}
}

// dup con eliminazione: nulla viene toccato prima della conferma.
func TestDupDeleteNeedsConfirmation(t *testing.T) {
	for _, answer := range []string{"n", "s"} {
		root := setup(t)
		m := New(root)
		press(t, m, " ", " ", "d")                      // segna archivio e import
		typeText(t, m, filepath.Join(root, "archivio")) // campo "Tieni sempre i file in"
		press(t, m, "down", " ")                        // Elimina le copie: sì
		press(t, m, "down", "down", "enter")            // fino al pulsante di avvio

		copia := filepath.Join(root, "import", "copia.orf")
		if m.run.phase != phaseConfirm {
			t.Fatalf("fase=%v note=%q\n%s", m.run.phase, m.run.note, outText(m))
		}
		if !exists(copia) {
			t.Fatal("la copia è stata eliminata prima della conferma")
		}
		if !strings.Contains(m.View(), "Eliminare davvero") {
			t.Errorf("manca la domanda:\n%s", m.View())
		}

		press(t, m, answer)
		if m.run.phase != phaseDone {
			t.Fatalf("fase=%v", m.run.phase)
		}
		if want := answer == "n"; exists(copia) != want {
			t.Errorf("risposta %q: copia presente = %v\n%s", answer, exists(copia), outText(m))
		}
		if !exists(filepath.Join(root, "archivio", "a.orf")) {
			t.Error("il file da tenere è stato eliminato")
		}
	}
}

// Il modulo di organize rifiuta una destinazione vuota e propone la
// cartella segnata.
func TestOrganizeForm(t *testing.T) {
	root := setup(t)
	m := New(root)
	press(t, m, "o", "up", "enter")
	if m.screen != screenForm || m.form.err == "" {
		t.Fatalf("destinazione vuota accettata: screen=%v", m.screen)
	}
	press(t, m, "esc", " ", "o")
	if got := m.form.text("dest"); got != filepath.Join(root, "archivio") {
		t.Errorf("destinazione proposta = %q", got)
	}
}

func TestExpandPath(t *testing.T) {
	home, _ := os.UserHomeDir()
	for in, want := range map[string]string{
		"":       "",
		"/a/b/":  "/a/b",
		"sub":    "/base/sub",
		"../x":   "/x",
		"~/Foto": filepath.Join(home, "Foto"),
		"~":      home,
	} {
		if got := expandPath(in, "/base"); got != want {
			t.Errorf("expandPath(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestOutputSplitsLines(t *testing.T) {
	var o output
	o.Write([]byte("uno\ndu"))
	o.Write([]byte("e\ntre"))
	o.Set("stato %d", 3)
	lines, status := o.take()
	if strings.Join(lines, "|") != "uno|due" || status != "stato 3" {
		t.Errorf("lines=%v status=%q", lines, status)
	}
	if lines, _ := o.take(); len(lines) != 0 {
		t.Errorf("take deve svuotare: %v", lines)
	}
}

func TestShortener(t *testing.T) {
	r := shortener(map[string]string{"/foto/import": "", "/foto/import/archivio": "archivio"})
	got := r.Replace("MOVE: /foto/import/a.jpg -> /foto/import/archivio/2023/a.jpg [x]")
	if want := "MOVE: a.jpg -> archivio/2023/a.jpg [x]"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestCommonParent(t *testing.T) {
	for want, dirs := range map[string][]string{
		"/a":   {"/a/b"},
		"/a/b": {"/a/b/c", "/a/b/d/e"},
		"/":    {"/a/b", "/c"},
	} {
		if got := commonParent(dirs); got != want {
			t.Errorf("commonParent(%v) = %q, want %q", dirs, got, want)
		}
	}
}

// Invio su un campo cartella apre il dialogo di scelta; la cartella
// scelta finisce nel campo.
func TestDirPicker(t *testing.T) {
	root := setup(t)
	m := New(root)
	press(t, m, "o", "enter")
	if m.screen != screenPick || m.pick.dir != root {
		t.Fatalf("screen=%v", m.screen)
	}
	if got := strings.Join(m.pick.subs, ","); got != "archivio,import" {
		t.Fatalf("sottocartelle = %s", got)
	}
	if v := m.View(); !strings.Contains(v, "Scegli la cartella") || !strings.Contains(v, "import/") {
		t.Errorf("dialogo inatteso:\n%s", v)
	}

	// Spazio sceglie la cartella evidenziata senza entrarci.
	press(t, m, "down", " ")
	if m.screen != screenForm || m.form.text("dest") != filepath.Join(root, "archivio") {
		t.Fatalf("screen=%v dest=%q", m.screen, m.form.text("dest"))
	}

	// Riaperto, parte dalla cartella già scelta; si sale, si entra in
	// import e Invio sulla prima riga sceglie la cartella mostrata.
	press(t, m, "enter")
	if m.pick.dir != filepath.Join(root, "archivio") {
		t.Fatalf("il dialogo parte da %s", m.pick.dir)
	}
	press(t, m, "backspace")
	if m.pick.dir != root || m.pick.highlighted() != filepath.Join(root, "archivio") {
		t.Fatalf("dopo su: dir=%s evidenziata=%s", m.pick.dir, m.pick.highlighted())
	}
	press(t, m, "down", "enter", "enter")
	if m.screen != screenForm || m.form.text("dest") != filepath.Join(root, "import") {
		t.Errorf("screen=%v dest=%q", m.screen, m.form.text("dest"))
	}

	// Esc chiude il dialogo senza cambiare il campo.
	press(t, m, "enter", "backspace", "esc")
	if m.screen != screenForm || m.form.text("dest") != filepath.Join(root, "import") {
		t.Errorf("dopo esc: screen=%v dest=%q", m.screen, m.form.text("dest"))
	}
}

func TestExistingDir(t *testing.T) {
	root := setup(t)
	if got := existingDir(filepath.Join(root, "archivio", "non", "esiste")); got != filepath.Join(root, "archivio") {
		t.Errorf("got %s", got)
	}
}
