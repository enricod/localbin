#!/usr/bin/env python3

import argparse
import hashlib
import json
import shutil
import subprocess
from datetime import datetime
from pathlib import Path


IMAGE_EXTENSIONS = {
    ".jpg", ".jpeg", ".heic", ".tif", ".tiff", ".png",
    ".cr2", ".cr3", ".nef", ".arw", ".raf", ".dng",
    ".orf", ".rw2", ".pef", ".srw", ".mos", ".3fr"
}


DATE_TAGS = [
    "DateTimeOriginal",
    "CreateDate",
    "MediaCreateDate",
    "FileModifyDate"
]


def is_image(path: Path) -> bool:
    return path.suffix.lower() in IMAGE_EXTENSIONS


def run_exiftool(path: Path) -> dict:
    cmd = [
        "exiftool",
        "-json",
        "-DateTimeOriginal",
        "-CreateDate",
        "-MediaCreateDate",
        "-FileModifyDate",
        str(path)
    ]

    result = subprocess.run(
        cmd,
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        text=True
    )

    if result.returncode != 0:
        raise RuntimeError(result.stderr.strip())

    data = json.loads(result.stdout)
    return data[0] if data else {}


def parse_exif_date(value: str) -> datetime | None:
    if not value:
        return None

    value = value.strip()
    value = value.replace("Z", "+00:00")

    formats = [
        "%Y:%m:%d %H:%M:%S",
        "%Y:%m:%d %H:%M:%S%z",
        "%Y-%m-%d %H:%M:%S",
        "%Y-%m-%d %H:%M:%S%z",
    ]

    for fmt in formats:
        try:
            return datetime.strptime(value, fmt)
        except ValueError:
            pass

    try:
        cleaned = value.split(".")[0]
        return datetime.strptime(cleaned[:19], "%Y:%m:%d %H:%M:%S")
    except ValueError:
        return None


def get_capture_datetime(path: Path) -> tuple[datetime | None, str | None]:
    try:
        metadata = run_exiftool(path)
    except Exception:
        return None, None

    for tag in DATE_TAGS:
        dt = parse_exif_date(metadata.get(tag))
        if dt:
            return dt, tag

    return None, None


def compute_sha256(path: Path) -> str:
    h = hashlib.sha256()
    with path.open("rb") as f:
        for chunk in iter(lambda: f.read(65536), b""):
            h.update(chunk)
    return h.hexdigest()


def find_existing_duplicate(src: Path, dest_dir: Path) -> Path | None:
    if not dest_dir.exists():
        return None
    candidates = [f for f in dest_dir.iterdir() if f.is_file()]
    if not candidates:
        return None
    src_hash = compute_sha256(src)
    for candidate in candidates:
        if compute_sha256(candidate) == src_hash:
            return candidate
    return None


def unique_destination_path(destination: Path) -> Path:
    if not destination.exists():
        return destination

    stem = destination.stem
    suffix = destination.suffix
    parent = destination.parent

    counter = 1
    while True:
        candidate = parent / f"{stem}_{counter:03d}{suffix}"
        if not candidate.exists():
            return candidate
        counter += 1


def organize_file(src: Path, dest_root: Path, mode: str, dry_run: bool) -> tuple[bool, str | None]:
    capture_dt, source_tag = get_capture_datetime(src)

    if not capture_dt:
        return False, f"NO DATE: {src}"

    year = capture_dt.strftime("%Y")
    day = capture_dt.strftime("%Y-%m-%d")

    dest_dir = dest_root / year / day

    if src.parent.resolve() == dest_dir.resolve():
        return True, None

    existing = find_existing_duplicate(src, dest_dir)

    if existing:
        return False, f"DUPLICATE: {src} -> {existing} (same SHA256)"

    dest_path = dest_dir / src.name
    dest_path = unique_destination_path(dest_path)

    action = "COPY" if mode == "copy" else "MOVE"

    if dry_run:
        return True, f"DRY RUN {action}: {src} -> {dest_path} [{source_tag}]"

    dest_dir.mkdir(parents=True, exist_ok=True)

    if mode == "copy":
        shutil.copy2(src, dest_path)
    elif mode == "move":
        shutil.move(str(src), str(dest_path))
    else:
        raise ValueError(f"Unknown mode: {mode}")

    return True, f"{action}: {src} -> {dest_path} [{source_tag}]"


def normalize_extensions(extensions: list[str] | None) -> set[str] | None:
    if not extensions:
        return None

    normalized = set()

    for ext in extensions:
        ext = ext.strip().lower()

        if not ext:
            continue

        if not ext.startswith("."):
            ext = f".{ext}"

        normalized.add(ext)

    return normalized or None


def should_process_file(path: Path, allowed_extensions: set[str] | None) -> bool:
    if allowed_extensions is not None:
        return path.suffix.lower() in allowed_extensions

    return is_image(path)


def main():
    parser = argparse.ArgumentParser(
        description="Organize photos by capture date into YYYY/YYYY-MM-DD folders."
    )

    parser.add_argument(
        "source",
        type=Path,
        help="Source folder, for example an external drive photo directory."
    )

    parser.add_argument(
        "destination",
        type=Path,
        help="Destination root folder."
    )

    parser.add_argument(
        "--mode",
        choices=["copy", "move"],
        default="copy",
        help="Copy or move files. Default: copy."
    )

    parser.add_argument(
        "--ext",
        nargs="+",
        help="Only process these extensions, for example: --ext .ORF .JPG .CR2"
    )

    parser.add_argument(
        "--dry-run",
        action="store_true",
        help="Show what would happen without changing files."
    )

    parser.add_argument(
        "--log",
        type=Path,
        default=Path("organize_photos.log"),
        help="Log file path. Default: organize_photos.log"
    )

    args = parser.parse_args()

    source = args.source.expanduser().resolve()
    destination = args.destination.expanduser().resolve()
    allowed_extensions = normalize_extensions(args.ext)

    if not source.exists():
        raise FileNotFoundError(f"Source does not exist: {source}")

    if not source.is_dir():
        raise NotADirectoryError(f"Source is not a directory: {source}")

    total = 0
    organized = 0
    skipped = 0
    duplicates = 0

    with args.log.open("w", encoding="utf-8") as log:
        for path in source.rglob("*"):
            if not path.is_file():
                continue

            if not should_process_file(path, allowed_extensions):
                continue

            total += 1
            ok, message = organize_file(path, destination, args.mode, args.dry_run)

            if message is not None:
                print(message)
                log.write(message + "\n")

            if ok:
                organized += 1
            elif message is not None and message.startswith("DUPLICATE:"):
                duplicates += 1
            else:
                skipped += 1

    summary = (
        f"\nDone.\n"
        f"Images found: {total}\n"
        f"Organized: {organized}\n"
        f"Duplicates skipped: {duplicates}\n"
        f"Skipped (no date): {skipped}\n"
        f"Log: {args.log.resolve()}\n"
    )

    print(summary)


if __name__ == "__main__":
    main()
