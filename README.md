# foto

Piccoli strumenti da riga di comando per la gestione delle fotografie, scritti
in Go. Un unico eseguibile, `foto`, con un sottocomando per ogni strumento:

| Comando         | Cosa fa                                                       |
|-----------------|---------------------------------------------------------------|
| `foto organize` | organizza le foto in cartelle `ANNO/ANNO-MM-GG` per data di scatto |
| `foto jxl`      | converte i JPEG in JPEG XL                                    |

## Dipendenze

`foto` è un eseguibile statico, ma per funzionare chiama alcuni programmi
esterni che devono essere installati sulla macchina.

### Per usarlo

| Programma  | Serve a                     | Fedora               | Debian / Ubuntu          | macOS (Homebrew) |
|------------|-----------------------------|----------------------|--------------------------|------------------|
| `exiftool` | `foto organize`             | `perl-Image-ExifTool` | `libimage-exiftool-perl` | `exiftool`       |
| `cjxl`     | `foto jxl`                  | `libjxl-utils`       | `libjxl-tools`           | `jpeg-xl`        |
| `djxl`     | tornare da `.jxl` a `.jpg` (facoltativo) | `libjxl-utils` | `libjxl-tools`     | `jpeg-xl`        |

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

Il progetto usa solo la libreria standard di Go, senza moduli esterni.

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

## Esempio: importare una scheda SD

```sh
# 1. controlla cosa succederebbe
foto organize -dry-run -log "" /run/media/$USER/SD/DCIM ~/Foto

# 2. copia nell'archivio
foto organize /run/media/$USER/SD/DCIM ~/Foto

# 3. converti i JPEG in JPEG XL, eliminando gli originali
foto jxl -r -delete ~/Foto/2026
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
```

Per aggiungere un comando: crea un package in `internal/`, poi aggiungi una
funzione `cmdNome` in `cmd/foto/main.go` e un `case` nello `switch` di `run`.

## Licenza

Vedi [LICENSE](LICENSE).
