# foto

Piccoli strumenti da riga di comando per la gestione delle fotografie, in Go.

## Requisiti

- Go 1.25+
- [exiftool](https://exiftool.org/) per `organize`: `sudo dnf install perl-Image-ExifTool`
- `cjxl` per `jxl`: `sudo dnf install libjxl-utils`

## Installazione

```sh
make install        # installa ~/.local/bin/foto
make test
```

## Comandi

### `foto organize` — organizza per data di scatto

```sh
foto organize [-move] [-dry-run] [-ext ORF,JPG] [-log FILE] SORGENTE DESTINAZIONE
```

Copia (o sposta con `-move`) le immagini di `SORGENTE` in
`DESTINAZIONE/ANNO/ANNO-MM-GG`. La data viene letta con exiftool dal primo tag
disponibile tra `DateTimeOriginal`, `CreateDate`, `MediaCreateDate`,
`FileModifyDate`.

- i file con lo stesso contenuto (SHA256) di uno già presente nella cartella
  di arrivo vengono saltati come duplicati;
- in caso di nome già usato si aggiunge un suffisso `_001`, `_002`, ...;
- se `DESTINAZIONE` è dentro `SORGENTE` non viene riletta;
- `-log ""` disattiva il file di log (default `organize_photos.log`).

### `foto jxl` — converte i JPEG in JPEG XL

```sh
foto jxl [-r] [-d DISTANZA] [-j JOBS] [-delete] DIRECTORY
```

Di default la conversione è una ricompressione lossless del JPEG (il JPEG
originale è ricostruibile con `djxl`). `-d 1.0` fa una conversione con perdita.
I `.jxl` esistenti vengono saltati e la data di modifica viene preservata.
I metadati EXIF vengono salvati non compressi, così exiftool (e quindi
`foto organize`) legge la data di scatto anche dai `.jxl`.

Le opzioni possono stare prima o dopo gli argomenti.
