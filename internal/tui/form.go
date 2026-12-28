package tui

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
)

type fieldKind int

const (
	fieldInfo fieldKind = iota // solo testo, non modificabile
	fieldText
	fieldDir // percorso di una cartella: si scrive o si sceglie sfogliando
	fieldBool
	fieldButton // ultima riga: avvia il comando
)

// formAction è ciò che il modulo chiede di fare dopo un tasto.
type formAction int

const (
	formNone formAction = iota
	formSubmit
	formCancel
	formPick // apri la scelta della cartella per il campo corrente
)

// field è una riga del modulo.
type field struct {
	key   string
	label string
	kind  fieldKind
	info  string // valore mostrato per fieldInfo
	input textinput.Model
	on    bool
	hint  string // spiegazione mostrata quando il campo è selezionato
}

// form è il modulo con le opzioni di un comando.
type form struct {
	command string // "organize", "jxl" o "dup"
	title   string
	fields  []field
	cursor  int
	err     string
}

func infoField(label, value string) field {
	return field{label: label, kind: fieldInfo, info: value}
}

func textField(key, label, value, hint string) field {
	in := textinput.New()
	in.Prompt = ""
	in.SetValue(value)
	in.CursorEnd()
	return field{key: key, label: label, kind: fieldText, input: in, hint: hint}
}

func dirField(key, label, value, hint string) field {
	f := textField(key, label, value, hint)
	f.kind = fieldDir
	return f
}

func boolField(key, label string, on bool, hint string) field {
	return field{key: key, label: label, kind: fieldBool, on: on, hint: hint}
}

func newForm(command, title string, fields ...field) *form {
	fields = append(fields, field{kind: fieldButton, label: "Avvia la prova"})
	f := &form{command: command, title: title, fields: fields}
	f.cursor = -1
	f.step(1)
	return f
}

// step sposta il cursore al prossimo campo modificabile.
func (f *form) step(delta int) {
	n := len(f.fields)
	for i, c := 0, f.cursor; i < n; i++ {
		c = (c + delta + n) % n
		if f.fields[c].kind != fieldInfo {
			f.cursor = c
			break
		}
	}
	for i := range f.fields {
		if k := f.fields[i].kind; k != fieldText && k != fieldDir {
			continue
		}
		if i == f.cursor {
			f.fields[i].input.Focus()
		} else {
			f.fields[i].input.Blur()
		}
	}
}

func (f *form) text(key string) string {
	for _, fl := range f.fields {
		if fl.key == key {
			return strings.TrimSpace(fl.input.Value())
		}
	}
	return ""
}

func (f *form) bool(key string) bool {
	for _, fl := range f.fields {
		if fl.key == key {
			return fl.on
		}
	}
	return false
}

// setText cambia il valore di un campo di testo o cartella.
func (f *form) setText(key, value string) {
	for i := range f.fields {
		if f.fields[i].key == key {
			f.fields[i].input.SetValue(value)
			f.fields[i].input.CursorEnd()
		}
	}
}

// update gestisce un tasto e dice cosa fare dopo. Invio fa la cosa
// naturale per il campo corrente: su una cartella apre la scelta, su un
// sì/no lo cambia, su un testo passa al campo dopo, sul pulsante avvia.
func (f *form) update(msg tea.KeyMsg) (formAction, tea.Cmd) {
	f.err = ""
	cur := &f.fields[f.cursor]
	switch msg.String() {
	case "esc":
		return formCancel, nil
	case "down", "tab":
		f.step(1)
		return formNone, nil
	case "up", "shift+tab":
		f.step(-1)
		return formNone, nil
	case "enter":
		switch cur.kind {
		case fieldButton:
			return formSubmit, nil
		case fieldDir:
			return formPick, nil
		case fieldBool:
			cur.on = !cur.on
		default:
			f.step(1)
		}
		return formNone, nil
	}
	var cmd tea.Cmd
	switch cur.kind {
	case fieldBool:
		if s := msg.String(); s == " " || s == "x" {
			cur.on = !cur.on
		}
	case fieldButton:
		if msg.String() == " " {
			return formSubmit, nil
		}
	case fieldText, fieldDir:
		cur.input, cmd = cur.input.Update(msg)
	}
	return formNone, cmd
}

// expandPath interpreta un percorso scritto nel modulo: "~" è la home,
// un percorso relativo parte dalla cartella mostrata nel browser.
func expandPath(p, base string) string {
	if p == "" {
		return ""
	}
	if p == "~" || strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			p = filepath.Join(home, strings.TrimPrefix(p, "~"))
		}
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(base, p)
	}
	return filepath.Clean(p)
}

// organizeForm, jxlForm e dupForm costruiscono i moduli dei tre comandi
// a partire dallo stato del browser.

func organizeForm(b *browser) *form {
	dest := ""
	if marked := b.markedDirs(); len(marked) == 1 {
		dest = marked[0]
	}
	return newForm("organize", "organize: organizza per data di scatto",
		infoField("Sorgente", b.dir),
		dirField("dest", "Destinazione", dest, "Cartella dell'archivio: le foto vanno in ANNO/ANNO-MM-GG. Invio per sfogliare, oppure scrivi il percorso (~ è la home)."),
		boolField("move", "Sposta invece di copiare", false, "Con lo spostamento i duplicati vengono eliminati dalla sorgente e i sidecar XMP seguono la foto."),
		textField("ext", "Solo estensioni", "", "Separate da virgola, es. ORF,JPG. Vuoto: tutte le immagini."),
	)
}

func jxlForm(b *browser) *form {
	return newForm("jxl", "jxl: converte i JPEG in JPEG XL",
		infoField("Cartella", b.dir),
		boolField("recursive", "Anche le sottocartelle", false, ""),
		textField("distance", "Distanza (con perdita)", "", "Vuoto: ricompressione senza perdita, reversibile. 1.0: perdita non visibile."),
		boolField("delete", "Elimina i JPEG originali", false, "Ogni JPEG viene eliminato solo dopo che la sua conversione è riuscita."),
	)
}

func dupForm(b *browser) *form {
	dirs := b.markedDirs()
	if len(dirs) == 0 {
		dirs = []string{b.dir}
	}
	fields := make([]field, 0, len(dirs)+3)
	for i, d := range dirs {
		label := ""
		if i == 0 {
			label = "Cartelle"
		}
		fields = append(fields, infoField(label, d))
	}
	fields = append(fields,
		dirField("prefer", "Tieni sempre i file in", "", "I file sotto questa cartella non vengono mai eliminati. Vuoto: si tiene il più vecchio. Invio per sfogliare."),
		boolField("delete", "Elimina le copie", false, "Prima vengono mostrati i gruppi trovati, poi viene chiesta conferma."),
		textField("ext", "Solo estensioni", "", "Separate da virgola, es. ORF,JPG. Vuoto: tutte le immagini."),
	)
	return newForm("dup", "dup: trova le foto identiche", fields...)
}
