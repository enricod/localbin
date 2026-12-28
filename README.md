# foto

Piccoli strumenti da riga di comando per la gestione delle fotografie, scritti
in Go. Un unico eseguibile, `foto`, con un sottocomando per ogni strumento:

| Comando         | Cosa fa                                                       |
|-----------------|---------------------------------------------------------------|
| `foto organize` | organizza le foto in cartelle `ANNO/ANNO-MM-GG` per data di scatto |
| `foto jxl`      | converte i JPEG in JPEG XL                                    |
| `foto dup`      | trova (ed eventualmente elimina) le foto identiche con nomi diversi |
| `foto tui`      | interfaccia a tutto schermo: naviga le cartelle e lancia i comandi  |

## Dipendenze

`foto` è un eseguibile statico, ma per funzionare chiama alcuni programmi
esterni che devono essere installati sulla macchina.

### Per usarlo

| Programma  | Serve a                     | Fedora               | Debian / Ubuntu          | macOS (Homebrew) |
|------------|-----------------------------|----------------------|--------------------------|------------------|
| `exiftool` | `foto organize`             | `perl-Image-ExifTool` | `libimage-exiftool-perl` | `exiftool`       |
| `cjxl`     | `foto jxl`                  | `libjxl-utils`       | `libjxl-tools`           | `jpeg-xl`        |
| `djxl`     | tornare da `.jxl` a `.jpg` (facoltativo) | `libjxl-utils` | `libjxl-tools`     | `jpeg-xl`        |

`foto dup` non richiede programmi esterni.

Facoltativo, solo su Fedora: `perl-IO-Compress-Brotli` permette a exiftool di
leggere le date dai `.jxl` creati senza `foto jxl`, cioè con i metadati
compressi (vedi sotto).

Su Fedora, tutto in un colpo:

```sh
sudo dnf install perl-Image-ExifTool libjxl-utils
```

Ogni comando controlla all'avvio che il programma che gli serve ci sia, e se
manca indica il pacchetto da installare. Per verificare a mano:

```sh
exiftool -ver && cjxl --version
```

Versioni con cui è stato provato: exiftool 13.55, libjxl 0.11.2.

### Per compilarlo

| Programma | Versione | Fedora   | Debian / Ubuntu | macOS (Homebrew) |
|-----------|----------|----------|-----------------|------------------|
| Go        | ≥ 1.25   | `golang` | `golang-go`     | `go`             |
| make      | qualsiasi | `make`  | `make`          | già presente     |

I comandi usano solo la libreria standard di Go. L'interfaccia `foto tui` usa
[Bubble Tea](https://github.com/charmbracelet/bubbletea), che `go build`
scarica da solo alla prima compilazione.

> Su Debian e Ubuntu meno recenti, il pacchetto `golang-go` può essere più
> vecchio di Go 1.25: in quel caso installa Go da <https://go.dev/dl/>.

## Installazione

```sh
make install        # compila e installa in ~/.local/bin/foto
```

Per installare altrove: `make install PREFIX=/usr/local`.

## Uso

```sh
foto -h             # elenco dei comandi
foto <comando> -h   # opzioni di un comando
```

Le opzioni possono stare prima o dopo gli argomenti: `foto organize -move src dst`
e `foto organize src dst -move` sono equivalenti.

Durante le operazioni lunghe, in fondo al terminale compare una riga di stato
che si aggiorna sul posto, con la fase in corso, un contatore e il tempo
trascorso:

```
Leggo le date con exiftool: 1200/8450  [0:42]
Confronto i contenuti: 310/1520 file, 4.2 GiB di 21.7 GiB  [3:05]
```

La riga viene scritta solo se l'output va su un terminale: non finisce nei file
di log né nell'output rediretto su file o in una pipe.

### `foto organize`: organizza per data di scatto

```sh
foto organize [-move] [-dry-run] [-ext ORF,JPG] [-log FILE] SORGENTE DESTINAZIONE
```

Cerca le immagini in `SORGENTE` e nelle sue sottocartelle e le copia (o le sposta
con `-move`) in `DESTINAZIONE/ANNO/ANNO-MM-GG`.

La data viene letta con exiftool dal primo tag disponibile, in quest'ordine:
`DateTimeOriginal`, `CreateDate`, `MediaCreateDate`, `FileModifyDate`.

| Opzione        | Descrizione                                                         |
|----------------|---------------------------------------------------------------------|
| `-move`        | sposta i file invece di copiarli                                    |
| `-dry-run`     | mostra cosa verrebbe fatto senza modificare nulla                   |
| `-ext LISTA`   | elabora solo queste estensioni, separate da virgola (es. `ORF,JPG`) |
| `-log FILE`    | file di log (default `organize_photos.log`; `-log ""` lo disattiva) |

Comportamento:

- **Duplicati**: un file con lo stesso contenuto (SHA256) di uno già presente
  nella cartella di arrivo viene saltato. Vale anche per i duplicati tra i
  file della sorgente: il primo viene organizzato, gli altri saltati, anche
  con `-dry-run`.
  Con `-move` il duplicato viene eliminato dalla sorgente, perché una copia
  identica è già in archivio (con `-dry-run` viene solo indicato).
- **Sidecar XMP**: con `-move` i file XMP che accompagnano la foto la seguono
  nella cartella di arrivo. Vengono riconosciuti `foto.orf.xmp` (darktable) e
  `foto.xmp` (Lightroom e altri); se la foto viene rinominata, il sidecar
  prende lo stesso nome. Se nella cartella di arrivo esiste già un sidecar con
  quel nome, quello della sorgente resta dov'è (`XMP SKIPPED:`). In copia, e
  per i duplicati eliminati dalla sorgente, i sidecar non vengono toccati.
- **Nomi in conflitto**: se il nome è già usato si aggiunge un suffisso
  `_001`, `_002`, ...
- **File già al loro posto**: vengono lasciati dove sono, quindi si può
  rilanciare il comando sulla stessa cartella (`foto organize -move foto foto`).
- **Destinazione dentro la sorgente**: non viene riletta.
- **Errori**: un file che non si riesce a copiare o spostare non ferma
  l'esecuzione. Viene segnalato con `ERROR:` e alla fine il comando esce con
  codice 1.
- Le copie mantengono permessi e data di modifica. `-move` funziona anche tra
  dischi diversi.

Estensioni elaborate di default: `jpg jpeg jxl heic tif tiff png cr2 cr3 nef arw
raf dng orf rw2 pef srw mos 3fr`.

Ogni file produce una riga, poi viene stampato un riepilogo:

```
COPY: /media/sd/DCIM/P5010001.ORF -> /foto/2023/2023-05-01/P5010001.ORF [DateTimeOriginal]
DUPLICATE: /media/sd/DCIM/P5010001_copia.ORF -> /foto/2023/2023-05-01/P5010001.ORF (same SHA256)
NO DATE: /media/sd/DCIM/screenshot.png

Fatto.
Immagini trovate:    3
Organizzate:         1
Duplicati saltati:   1
Senza data (saltate): 1
```

### `foto jxl`: converte i JPEG in JPEG XL

```sh
foto jxl [-r] [-d DISTANZA] [-j JOBS] [-delete] DIRECTORY
```

| Opzione       | Descrizione                                                       |
|---------------|-------------------------------------------------------------------|
| `-r`          | cerca anche nelle sottodirectory                                  |
| `-d DISTANZA` | conversione con perdita (es. `1.0`); default: ricompressione lossless |
| `-j JOBS`     | conversioni in parallelo (default: numero di CPU)                 |
| `-delete`     | elimina il JPEG originale dopo una conversione riuscita           |

- Di default la conversione è una **ricompressione lossless**: il JPEG originale
  si può ricostruire identico con `djxl foto.jxl foto.jpg`. In genere il file
  diventa circa il 20% più piccolo.
- I `.jxl` già esistenti vengono saltati, e in quel caso il JPEG non viene
  eliminato nemmeno con `-delete`.
- Se due JPEG darebbero lo stesso `.jxl` (es. `foto.jpg` e `foto.jpeg`), viene
  convertito solo il primo; l'altro viene saltato e non viene mai eliminato.
- La data di modifica del file viene preservata.
- I metadati EXIF vengono salvati **non compressi** (`cjxl --compress_boxes=0`),
  così exiftool, e quindi `foto organize`, legge la data di scatto anche dai
  `.jxl`.

> I `.jxl` creati con le impostazioni di default di cjxl hanno i metadati
> compressi con Brotli: per leggerli exiftool ha bisogno di
> `sudo dnf install perl-IO-Compress-Brotli`.

### `foto dup`: trova le foto duplicate

```sh
foto dup [-delete] [-dry-run] [-prefer DIR] [-ext JPG,ORF] [-j JOBS] DIRECTORY...
```

Cerca nelle cartelle indicate, e nelle loro sottocartelle, le immagini con
**contenuto identico** (stesso SHA256), anche se hanno nomi diversi. Di default
le **elenca e basta**, senza modificare nulla.

| Opzione       | Descrizione                                                     |
|---------------|-----------------------------------------------------------------|
| `-delete`     | elimina le copie, tenendo un file per gruppo                    |
| `-dry-run`    | con `-delete`, mostra cosa verrebbe eliminato senza eliminarlo  |
| `-prefer DIR` | tieni sempre i file sotto questa cartella                       |
| `-ext LISTA`  | considera solo queste estensioni, separate da virgola           |
| `-j JOBS`     | file letti in parallelo (default: numero di CPU)                |

In ogni gruppo si tiene un solo file: il più vecchio (data di modifica) e, a
parità di data, quello con il percorso più corto.

Con `-prefer DIR` si tengono invece **tutti** i file che stanno sotto `DIR`,
anche se identici tra loro: vengono eliminate solo le copie che stanno fuori.
Così `foto dup -prefer ~/Foto -delete ~/Foto ~/Scaricati` ripulisce
`~/Scaricati` senza toccare l'archivio. `DIR` deve esistere ed essere una delle
cartelle esaminate, una loro sottocartella o una cartella che le contiene:
altrimenti il comando si ferma con un errore.

```
3 file identici · 2.9 MiB · sha256 50a9f4b32f4d
  tieni      /home/me/Foto/2023/2023-05-01/P5010001.ORF
  duplicato  /home/me/Scaricati/foto_copia.orf
  duplicato  /home/me/Scaricati/altra.ORF

File esaminati:       1520
Gruppi di duplicati:  1
Copie eliminabili:    2
Spazio recuperabile:  5.7 MiB
```

- L'hash viene calcolato solo per i file che hanno la stessa dimensione di
  almeno un altro file, quindi la scansione è veloce anche su archivi grandi.
- Gli hard link e le cartelle passate più volte non contano come duplicati.
- I file vuoti vengono ignorati.
- I link simbolici nelle cartelle indicate vengono seguiti; i percorsi stampati
  sono quelli reali.
- Una cartella o un file che non si riesce a leggere viene segnalato con
  `ERRORE:` e saltato; la ricerca continua e alla fine il comando esce con
  codice 1.
- Con `-delete`, prima di eliminare una copia il programma ricalcola l'hash sia
  del file da tenere sia della copia: se uno dei due è cambiato, non elimina
  nulla. Controlla anche che i due percorsi non portino allo stesso file.
- Non riconosce la stessa foto salvata in formati diversi, per esempio un `.jpg`
  e il `.jxl` ottenuto convertendolo.

### `foto tui`: interfaccia a tutto schermo

```sh
foto tui [DIRECTORY]      # senza argomento parte dalla directory corrente
```

A sinistra c'è il contenuto della cartella, a destra i dettagli della voce
selezionata: per una cartella il numero di immagini per tipo e lo spazio
occupato, per un'immagine la data di scatto e gli eventuali sidecar XMP.

| Tasto                 | Azione                                              |
|-----------------------|-----------------------------------------------------|
| `↑` `↓` (o `j` `k`)   | muove il cursore                                    |
| `Invio` / `Backspace` | entra nella cartella / torna alla superiore         |
| `Spazio`              | segna una cartella (`c` toglie tutti i segni)       |
| `o` `x` `d`           | lancia `organize`, `jxl`, `dup`                     |
| `?` / `q`             | aiuto / esce                                        |

- `organize` e `jxl` lavorano sulla cartella mostrata. Per `organize`, se è
  segnata una sola cartella viene proposta come destinazione.
- `dup` cerca nelle cartelle segnate, o in quella mostrata se non ce ne sono.
- Nei campi che chiedono una cartella (la destinazione di `organize`, la
  cartella da tenere di `dup`) `Invio` apre un dialogo per sceglierla
  sfogliando; in alternativa si può scrivere il percorso.
- Ogni comando apre un modulo con le sue opzioni e poi esegue una **prova** che
  non modifica nulla. I file vengono toccati solo dopo aver risposto `s` alla
  domanda di conferma.
- Durante l'esecuzione `Esc` interrompe.

## Esempio: importare una scheda SD

```sh
# 1. controlla cosa succederebbe
foto organize -dry-run -log "" /run/media/$USER/SD/DCIM ~/Foto

# 2. copia nell'archivio
foto organize /run/media/$USER/SD/DCIM ~/Foto

# 3. converti i JPEG in JPEG XL, eliminando gli originali
foto jxl -r -delete ~/Foto/2026

# 4. elimina le copie rimaste altrove, tenendo quelle dell'archivio
foto dup -prefer ~/Foto ~/Foto ~/Scaricati            # prima controlla
foto dup -prefer ~/Foto -delete ~/Foto ~/Scaricati
```

## Sviluppo

```sh
make build   # compila in bin/foto
make test    # esegue i test
make vet     # go vet
```

Alcuni test usano `cjxl` ed `exiftool` veri: se non sono installati vengono
saltati.

```
cmd/foto/            avvio e parsing dei sottocomandi
internal/cli/        opzioni mescolate agli argomenti posizionali
internal/exif/       lettura delle date tramite exiftool (a blocchi di 500 file)
internal/organize/   logica di "foto organize"
internal/jxl/        logica di "foto jxl"
internal/dup/        logica di "foto dup"
internal/media/      estensioni delle immagini e calcolo SHA256, comuni ai comandi
internal/progress/   riga di stato mostrata durante le operazioni lunghe
internal/tui/        interfaccia a tutto schermo ("foto tui")
```

Per aggiungere un comando: crea un package in `internal/`, poi aggiungi una
funzione `cmdNome` in `cmd/foto/main.go` e un `case` nello `switch` di `run`.

## Licenza

Vedi [LICENSE](LICENSE).
