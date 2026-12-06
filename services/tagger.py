"""Tag one newly downloaded staging MP3 from an explicit JSON manifest.

Invoked by the Go downloader using ``python3 -c <embedded source>``. This is
not a library repair command: the caller supplies authoritative identity fields
and only publishes the file after this process succeeds. Audio is never encoded.
"""

import datetime
import hashlib
import json
import math
import os
from pathlib import Path
import re
import shutil
import stat
import struct
import subprocess
import sys
import tempfile
import zlib

from mutagen.id3 import APIC, ID3, ID3NoHeaderError, TALB, TDRC, TIT2, TPE1, TPE2, TPOS, TRCK, TXXX

MAX_TAG_BYTES = 16 * 1024 * 1024
MAX_COVER_BYTES = 12 * 1024 * 1024
MAX_MANIFEST_BYTES = 128 * 1024
IDENTITY_FRAMES = ("TIT2", "TPE1", "TPE2", "TALB", "TDRC", "TDOR", "TYER", "TDAT", "TIME", "TRCK", "TPOS", "TSOP", "TSO2", "TSOA", "TSOT")
IDENTITY_ALIASES = {
    "artist", "artists", "title", "album", "albumartist", "albumartists",
    "artistcredit", "artistscredit", "albumartistcredit", "albumartistscredit",
    "track", "tracknumber", "disc", "discnumber", "date", "year", "releasetype",
    "musicbrainzalbumtype",
}


def snapshot(path):
    s = path.lstat()
    if not stat.S_ISREG(s.st_mode):
        raise ValueError("Staging input must be a regular file, not a symlink")
    return (s.st_dev, s.st_ino, s.st_size, s.st_mtime_ns, s.st_ctime_ns, s.st_nlink)


def checked_path(raw):
    if not isinstance(raw, str) or not raw:
        raise ValueError("A file path is required")
    p = Path(raw)
    if not p.is_absolute() or p.resolve(strict=True) != p:
        raise ValueError("File paths must be absolute and must not traverse symlinks")
    snapshot(p)
    return p


def placeholder(value):
    return isinstance(value, str) and value.strip().casefold() == "na"


def text_value(value, name, required=False):
    if value is None:
        value = ""
    if not isinstance(value, str):
        raise ValueError(name + " must be a string")
    value = value.strip()
    if placeholder(value):
        value = ""
    if required and not value:
        raise ValueError(name + " is required and cannot be NA")
    if len(value) > 4096 or any(ord(c) < 32 or 127 <= ord(c) < 160 for c in value):
        raise ValueError(name + " contains unsupported text")
    return value


def position_value(value, name):
    if value is None or value == "":
        return 0
    if isinstance(value, bool) or not isinstance(value, int) or not 0 <= value <= 9999:
        raise ValueError(name + " must be an integer from 0 to 9999")
    return value


def validate_manifest(value):
    if not isinstance(value, dict):
        raise ValueError("Manifest must be a JSON object")
    result = {k: text_value(value.get(k), k, k in ("artist", "title"))
              for k in ("artist", "title", "album", "album_artist", "date", "release_type")}
    if result["release_type"] not in ("", "album", "single", "ep"):
        raise ValueError("release_type must be album, single, ep or empty")
    date = result["date"]
    if date:
        if not re.fullmatch(r"[12]\d{3}(?:-\d{2}(?:-\d{2})?)?", date):
            raise ValueError("date must be YYYY, YYYY-MM or YYYY-MM-DD")
        datetime.date.fromisoformat(date + "-01-01" if len(date) == 4 else date + "-01" if len(date) == 7 else date)
    for field in ("track_number", "disc_number"):
        result[field] = position_value(value.get(field), field)
    result["path"] = checked_path(value.get("path"))
    if result["path"].suffix.casefold() != ".mp3":
        raise ValueError("Staging input must have an MP3 extension")
    result["cover_path"] = checked_path(value["cover_path"]) if value.get("cover_path") else None
    return result


def probe(path, frames=False):
    entries = "format=format_name,duration:format_tags:stream=codec_type,codec_name,width,height:stream_disposition=attached_pic"
    args = ["ffprobe", "-v", "error", "-show_entries", entries]
    if frames:
        args.extend(["-show_frames", "-select_streams", "v:0"])
    args.extend(["-of", "json", str(path)])
    p = subprocess.run(args, capture_output=True, text=True, timeout=60)
    if p.returncode or (frames and p.stderr.strip()):
        raise ValueError("ffprobe could not validate the " + ("cover image" if frames else "audio file"))
    return json.loads(p.stdout)


def validate_audio(path):
    value = probe(path)
    streams = value.get("streams", [])
    audio = [s for s in streams if s.get("codec_type") == "audio"]
    if len(audio) != 1 or audio[0].get("codec_name") != "mp3" or value.get("format", {}).get("format_name") != "mp3":
        raise ValueError("Staging file is not one MP3 audio stream in an MP3 container")
    if any(s.get("codec_type") != "audio" and not s.get("disposition", {}).get("attached_pic") for s in streams):
        raise ValueError("Unexpected non-audio stream in the staging file")
    duration = float(value.get("format", {}).get("duration", 0))
    if not math.isfinite(duration) or duration <= 0:
        raise ValueError("Staging audio has no finite positive duration")
    return value


def audio_region(path):
    """Exclude only known metadata envelopes; reject ambiguous tail/tag layouts."""
    with path.open("rb") as f:
        size = f.seek(0, 2)
        f.seek(0)
        header = f.read(10)
        start, end = 0, size
        if header[:3] == b"ID3":
            if len(header) != 10 or header[3] not in (3, 4) or header[4] or header[5]:
                raise ValueError("Only simple ID3v2.3/v2.4 staging tags are supported")
            if any(b & 128 for b in header[6:10]):
                raise ValueError("Invalid ID3 synchsafe size")
            tag_size = sum(b << shift for b, shift in zip(header[6:10], (21, 14, 7, 0)))
            if tag_size > MAX_TAG_BYTES:
                raise ValueError("ID3 tag exceeds the 16 MiB limit")
            start = 10 + tag_size
        if size >= 128:
            f.seek(-128, 2)
            if f.read(3) == b"TAG":
                end -= 128
        if end >= 32:
            f.seek(end - 32)
            if f.read(8) == b"APETAGEX":
                raise ValueError("APEv2 shadow metadata requires separate review")
        if end >= 10:
            f.seek(end - 10)
            if f.read(3) == b"3DI":
                raise ValueError("Appended ID3 metadata requires separate review")
        if start >= end:
            raise ValueError("No audio bytes remain outside the ID3 tags")
    return start, end


def audio_digest(path):
    start, end = audio_region(path)
    h = hashlib.sha256()
    with path.open("rb") as f:
        f.seek(start)
        remaining = end - start
        while remaining:
            block = f.read(min(remaining, 1024 * 1024))
            if not block:
                raise ValueError("Audio changed while hashing")
            h.update(block)
            remaining -= len(block)
    return h.hexdigest()


def cover_dimensions(data):
    """Bound dimensions before asking ffprobe to decode untrusted image bytes."""
    if data.startswith(b"\x89PNG\r\n\x1a\n"):
        pos, dimensions, image_data, ended = 8, None, False, False
        while pos < len(data):
            if pos + 12 > len(data):
                raise ValueError("Truncated PNG")
            size = int.from_bytes(data[pos:pos + 4], "big")
            end = pos + size + 12
            if end > len(data):
                raise ValueError("Truncated PNG chunk")
            kind, payload = data[pos + 4:pos + 8], data[pos + 8:pos + 8 + size]
            if zlib.crc32(kind + payload) & 0xffffffff != int.from_bytes(data[end - 4:end], "big"):
                raise ValueError("Invalid PNG checksum")
            if pos == 8:
                if kind != b"IHDR" or size != 13:
                    raise ValueError("Invalid PNG header")
                dimensions = struct.unpack(">II", payload[:8])
            elif kind == b"IHDR":
                raise ValueError("Duplicate PNG header")
            if kind == b"IDAT":
                image_data = True
            if kind == b"IEND":
                if size or end != len(data):
                    raise ValueError("Invalid PNG end")
                ended = True
            pos = end
        if not image_data or not ended or not dimensions:
            raise ValueError("Incomplete PNG")
        return "image/png", dimensions
    if data.startswith(b"\xff\xd8") and data.endswith(b"\xff\xd9"):
        pos = 2
        while pos + 4 <= len(data):
            if data[pos] != 255:
                raise ValueError("Invalid JPEG marker")
            while pos < len(data) and data[pos] == 255:
                pos += 1
            if pos >= len(data):
                break
            marker = data[pos]
            pos += 1
            if marker in (0xD9, 0xDA):
                break
            if marker in range(0xD0, 0xD8) or marker == 0x01:
                continue
            if pos + 2 > len(data):
                break
            length = int.from_bytes(data[pos:pos + 2], "big")
            if length < 2 or pos + length > len(data):
                raise ValueError("Truncated JPEG segment")
            if marker in (0xC0, 0xC1, 0xC2, 0xC3, 0xC5, 0xC6, 0xC7, 0xC9, 0xCA, 0xCB, 0xCD, 0xCE, 0xCF):
                if length < 8:
                    raise ValueError("Invalid JPEG frame")
                height, width = struct.unpack(">HH", data[pos + 3:pos + 7])
                return "image/jpeg", (width, height)
            pos += length
    raise ValueError("Cover must be a complete JPEG or PNG")


def load_cover(path):
    if path is None:
        return None
    before = snapshot(path)
    if not 0 < before[2] <= MAX_COVER_BYTES:
        raise ValueError("Cover must be nonempty and at most 12 MiB")
    data = path.read_bytes()
    mime, (width, height) = cover_dimensions(data)
    if not 0 < width <= 12000 or not 0 < height <= 12000 or width * height > 40_000_000:
        raise ValueError("Cover dimensions exceed the limit")
    probed = probe(path, frames=True)
    streams = probed.get("streams", [])
    if len(streams) != 1 or streams[0].get("codec_name") not in ("png", "mjpeg"):
        raise ValueError("Cover is not a supported still image")
    decoded = probed.get("frames", [])
    if len(decoded) != 1 or (decoded[0].get("width"), decoded[0].get("height")) != (width, height):
        raise ValueError("Cover did not decode as one complete image")
    if snapshot(path) != before:
        raise ValueError("Cover changed during validation")
    return {"data": data, "mime": mime, "snapshot": before}


def clean_and_assign(tags, values, cover):
    for key in IDENTITY_FRAMES:
        tags.delall(key)
    for key, frame in list(tags.items()):
        if key.startswith("TXXX:"):
            descriptor = re.sub(r"[ _-]", "", frame.desc).casefold()
            if descriptor in IDENTITY_ALIASES or descriptor.startswith("musicbrainz"):
                del tags[key]
                continue
        if key.startswith("UFID:") and getattr(frame, "owner", "").rstrip("/") in ("http://musicbrainz.org", "https://musicbrainz.org"):
            del tags[key]
            continue
        text = getattr(frame, "text", None)
        if isinstance(text, list):
            kept = [part for part in text if not placeholder(str(part))]
            if len(kept) != len(text):
                if kept:
                    frame.text = kept
                else:
                    del tags[key]
        elif placeholder(text):
            del tags[key]
    for name, cls in (("artist", TPE1), ("title", TIT2), ("album", TALB), ("album_artist", TPE2), ("date", TDRC)):
        if values[name]:
            tags.add(cls(encoding=3, text=[values[name]]))
    for name, cls in (("track_number", TRCK), ("disc_number", TPOS)):
        if values[name]:
            tags.add(cls(encoding=3, text=[str(values[name])]))
    if values["release_type"]:
        tags.add(TXXX(encoding=3, desc="MusicBrainz Album Type", text=[values["release_type"]]))
    # Only the catalog cover selected by the caller is authoritative here.
    tags.delall("APIC")
    if cover:
        tags.add(APIC(encoding=3, mime=cover["mime"], type=3, desc="Front cover", data=cover["data"]))


def verify_tags(path, values, cover):
    probed = validate_audio(path)
    observed = probed.get("format", {}).get("tags", {})
    canonical = {re.sub(r"[ _-]", "", k).casefold(): v for k, v in observed.items()}
    expected = {"artist": values["artist"], "title": values["title"], "album": values["album"],
                "albumartist": values["album_artist"], "date": values["date"],
                "track": str(values["track_number"]) if values["track_number"] else "",
                "disc": str(values["disc_number"]) if values["disc_number"] else "",
                "musicbrainzalbumtype": values["release_type"]}
    for key, value in expected.items():
        actual = canonical.get(key, "")
        if actual != value:
            raise ValueError("Written metadata did not validate: " + key)
    if any(placeholder(v) for v in observed.values()):
        raise ValueError("A literal NA value remains in the written metadata")
    loaded = ID3(path, load_v1=False)
    for frame in loaded.values():
        value = getattr(frame, "text", None)
        if placeholder(value) or isinstance(value, list) and any(placeholder(str(v)) for v in value):
            raise ValueError("A literal NA value remains in an ID3 frame")
    pictures = loaded.getall("APIC")
    if cover:
        if len(pictures) != 1 or pictures[0].data != cover["data"] or pictures[0].type != 3:
            raise ValueError("Written album artwork did not validate")
        if not any(s.get("disposition", {}).get("attached_pic") for s in probed.get("streams", [])):
            raise ValueError("ffprobe did not recognize the embedded cover")
    elif pictures:
        raise ValueError("Unexpected unverified artwork remains")
    with path.open("rb") as f:
        if f.seek(0, 2) >= 128:
            f.seek(-128, 2)
            if f.read(3) == b"TAG":
                raise ValueError("An ID3v1 shadow tag remains")
    return observed, float(probed["format"]["duration"])


def fsync_directory(path):
    fd = os.open(path, os.O_RDONLY | getattr(os, "O_DIRECTORY", 0))
    try:
        os.fsync(fd)
    finally:
        os.close(fd)


def process(manifest):
    values = validate_manifest(manifest)
    path = values["path"]
    before = snapshot(path)
    if before[5] != 1:
        raise ValueError("Hard-linked staging input is not supported")
    validate_audio(path)
    original_hash = audio_digest(path)
    cover = load_cover(values["cover_path"])
    try:
        tags = ID3(path)
    except ID3NoHeaderError:
        tags = ID3()
    if any(tags.getall(k) for k in ("SIGN", "CHAP", "ASPI", "SEEK", "RBUF")) or tags.unknown_frames:
        raise ValueError("Unsupported signed, offset-based or unknown staging ID3 frames")
    clean_and_assign(tags, values, cover)
    if snapshot(path) != before:
        raise ValueError("Staging input changed during validation")
    fd, filename = tempfile.mkstemp(prefix=".lastfminer-tags-", suffix=".mp3", dir=path.parent)
    os.close(fd)
    temporary = Path(filename)
    replaced = False
    try:
        shutil.copyfile(path, temporary)
        tags.save(temporary, v1=0, v2_version=4)
        written_hash = audio_digest(temporary)
        if written_hash != original_hash:
            raise ValueError("Encoded audio bytes changed while tagging")
        observed, duration = verify_tags(temporary, values, cover)
        source_stat = path.stat()
        os.chmod(temporary, stat.S_IMODE(source_stat.st_mode))
        if (temporary.stat().st_uid, temporary.stat().st_gid) != (source_stat.st_uid, source_stat.st_gid):
            os.chown(temporary, source_stat.st_uid, source_stat.st_gid)
        with temporary.open("rb") as f:
            os.fsync(f.fileno())
        checked_path(str(path))
        if snapshot(path) != before:
            raise ValueError("Staging input changed before replacement")
        if cover and snapshot(values["cover_path"]) != cover["snapshot"]:
            raise ValueError("Catalog cover changed before replacement")
        os.replace(temporary, path)
        replaced = True
        fsync_directory(path.parent)
        if audio_digest(path) != original_hash:
            raise ValueError("Post-write audio verification failed; staging file must not be published")
        issues = [{"field": name, "reason": "metadata_unavailable"}
                  for name in ("album", "album_artist", "date", "release_type") if not values[name]]
        if not cover:
            issues.append({"field": "cover", "reason": "catalog_cover_unavailable"})
        return {"ok": True, "tags": observed, "embedded_cover": bool(cover), "duration": duration,
                "audio_sha256_before": original_hash, "audio_sha256_after": written_hash,
                "issues": issues}
    finally:
        if not replaced:
            temporary.unlink(missing_ok=True)


def main():
    raw = sys.stdin.buffer.read(MAX_MANIFEST_BYTES + 1)
    if len(raw) > MAX_MANIFEST_BYTES:
        raise ValueError("Metadata manifest exceeds 128 KiB")
    result = process(json.loads(raw))
    print(json.dumps(result, ensure_ascii=False, separators=(",", ":")))


if __name__ == "__main__":
    try:
        main()
    except Exception as exc:
        print(json.dumps({"ok": False, "error": str(exc)}, ensure_ascii=False), file=sys.stderr)
        sys.exit(1)
