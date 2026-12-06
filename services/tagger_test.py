"""Offline tests for the newly downloaded MP3 tagger (requires ffmpeg/mutagen)."""
import copy
import hashlib
import importlib.util
import json
import os
from pathlib import Path
import shutil
import struct
import subprocess
import sys
import tempfile
import unittest
from unittest import mock
import zlib

from mutagen.id3 import APIC, COMM, ID3, TALB, TCON, TDRC, TIT2, TPE1, TPE2, TXXX

SPEC = importlib.util.spec_from_file_location("miner_tagger", Path(__file__).with_name("tagger.py"))
tagger = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(tagger)


def png():
    def chunk(kind, body):
        return struct.pack(">I", len(body)) + kind + body + struct.pack(">I", zlib.crc32(kind + body) & 0xffffffff)
    return (b"\x89PNG\r\n\x1a\n" + chunk(b"IHDR", struct.pack(">IIBBBBB", 2, 2, 8, 2, 0, 0, 0))
            + chunk(b"IDAT", zlib.compress((b"\x00" + b"\x33\x88\xbb" * 2) * 2)) + chunk(b"IEND", b""))


def packet_hash(path):
    p = subprocess.run(["ffmpeg", "-v", "error", "-i", str(path), "-map", "0:a:0", "-c:a", "copy",
                        "-f", "hash", "-hash", "sha256", "-"], capture_output=True, text=True, check=True)
    return p.stdout.strip()


class TaggerTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        if not shutil.which("ffmpeg") or not shutil.which("ffprobe"):
            raise unittest.SkipTest("ffmpeg and ffprobe are required")
        cls.shared = tempfile.TemporaryDirectory(prefix="miner-tagger-fixture-")
        cls.base = Path(cls.shared.name) / "base.mp3"
        subprocess.run(["ffmpeg", "-v", "error", "-f", "lavfi", "-i", "sine=frequency=440:duration=0.4",
                        "-c:a", "libmp3lame", "-id3v2_version", "3", str(cls.base)], check=True, capture_output=True)

    @classmethod
    def tearDownClass(cls):
        cls.shared.cleanup()

    def setUp(self):
        self.temp = tempfile.TemporaryDirectory(prefix="miner-tagger-test-")
        self.directory = Path(self.temp.name)
        self.audio = self.directory / "incoming.mp3"
        shutil.copyfile(self.base, self.audio)
        self.cover = self.directory / "front.png"
        self.cover.write_bytes(png())
        self.manifest = {"path": str(self.audio), "artist": "Opeth", "title": "Burden", "album": "Watershed",
                         "album_artist": "Opeth", "date": "2008", "track_number": 4, "disc_number": 1,
                         "release_type": "album", "cover_path": str(self.cover)}

    def tearDown(self):
        self.temp.cleanup()

    def seed_tags(self, legacy=True):
        tags = ID3(self.audio)
        for cls in (TIT2, TPE1, TPE2, TALB):
            tags.add(cls(encoding=3, text=["NA"]))
        tags.add(TDRC(encoding=3, text=["2026-05-02"]))
        tags.add(COMM(encoding=3, lang="eng", desc="source", text=["https://example.test/video"]))
        tags.add(COMM(encoding=3, lang="eng", desc="placeholder", text=["NA"]))
        tags.add(TXXX(encoding=3, desc="ARTIST_CREDIT", text=["Wrong uploader"]))
        tags.add(TXXX(encoding=3, desc="RELEASETYPE", text=["NA"]))
        tags.add(TXXX(encoding=3, desc="misc", text=["NA"]))
        tags.add(TCON(encoding=3, text=["NA"]))
        tags.save(self.audio, v1=2 if legacy else 0, v2_version=4)

    def test_all_authoritative_tags_cover_and_legacy_cleanup_preserve_audio(self):
        self.seed_tags()
        old_packets = packet_hash(self.audio)
        self.assertEqual(self.audio.read_bytes()[-128:-125], b"TAG")
        result = tagger.process(self.manifest)
        self.assertTrue(result["ok"])
        self.assertEqual(result["audio_sha256_before"], result["audio_sha256_after"])
        self.assertEqual(packet_hash(self.audio), old_packets)
        self.assertNotEqual(self.audio.read_bytes()[-128:-125], b"TAG")
        tags = ID3(self.audio)
        self.assertEqual(str(tags["TPE1"]), "Opeth")
        self.assertEqual(str(tags["TIT2"]), "Burden")
        self.assertEqual(str(tags["TALB"]), "Watershed")
        self.assertEqual(str(tags["TPE2"]), "Opeth")
        self.assertEqual(str(tags["TDRC"]), "2008")
        self.assertEqual(str(tags["TRCK"]), "4")
        self.assertEqual(str(tags["TPOS"]), "1")
        self.assertEqual(str(tags["TXXX:MusicBrainz Album Type"]), "album")
        self.assertNotIn("TXXX:ARTIST_CREDIT", tags)
        self.assertNotIn("TXXX:RELEASETYPE", tags)
        self.assertNotIn("TCON", tags)
        self.assertIn("https://example.test/video", str(tags["COMM:source:eng"]))
        self.assertTrue(result["embedded_cover"])
        self.assertEqual(tags.getall("APIC")[0].data, png())
        self.assertEqual(result["issues"], [])

    def test_unknown_album_year_and_type_are_absent_not_guessed(self):
        self.seed_tags()
        values = dict(self.manifest, album="", album_artist="", date="", release_type="", track_number=0, disc_number=0, cover_path="")
        result = tagger.process(values)
        tags = ID3(self.audio)
        for frame in ("TALB", "TPE2", "TDRC", "TRCK", "TPOS", "TXXX:MusicBrainz Album Type"):
            self.assertNotIn(frame, tags)
        self.assertEqual({i["field"] for i in result["issues"]}, {"album", "album_artist", "date", "release_type", "cover"})
        self.assertFalse(result["embedded_cover"])

    def test_symbols_unicode_percent_colon_and_quotes_are_literal(self):
        values = dict(self.manifest, artist="†††", album_artist="†††", title="任務: 100% '$(touch /tmp/not-run)'", album="Музыка: %(artist)s")
        result = tagger.process(values)
        self.assertEqual(result["tags"]["artist"], "†††")
        self.assertEqual(result["tags"]["title"], values["title"])
        self.assertEqual(result["tags"]["album"], values["album"])

    def test_unicode_path_never_uses_a_shell(self):
        dest = self.directory / "††† - 任務 '$()'.mp3"
        self.audio.rename(dest)
        values = dict(self.manifest, path=str(dest), release_type="single")
        result = tagger.process(values)
        self.assertTrue(result["ok"])
        self.assertEqual(result["tags"]["MusicBrainz Album Type"], "single")

    def test_optional_na_values_are_removed(self):
        values = dict(self.manifest, album=" NA ", album_artist="na", date="NA", release_type="NA")
        result = tagger.process(values)
        self.assertNotIn("album", result["tags"])
        self.assertNotIn("album_artist", result["tags"])

    def test_required_na_missing_and_invalid_values_leave_original_unchanged(self):
        before = self.audio.read_bytes()
        for updates in ({"artist": "NA"}, {"title": ""}, {"artist": "Opeth\nOther"}, {"track_number": True},
                        {"disc_number": -1}, {"release_type": "unknown"}, {"date": "2024-02-30"}, {"date": "2024-13"}):
            with self.subTest(updates=updates), self.assertRaises((ValueError, TypeError)):
                tagger.process(dict(self.manifest, **updates))
            self.assertEqual(self.audio.read_bytes(), before)

    def test_full_and_partial_dates_validate(self):
        for date in ("2024-02", "2024-02-29"):
            with self.subTest(date=date):
                self.assertEqual(tagger.process(dict(self.manifest, date=date))["tags"]["date"], date)

    def test_invalid_cover_does_not_change_audio_file(self):
        before = self.audio.read_bytes()
        self.cover.write_bytes(b"<html>HTTP 404</html>")
        with self.assertRaises(ValueError):
            tagger.process(self.manifest)
        self.assertEqual(self.audio.read_bytes(), before)

    def test_truncated_cover_and_invalid_png_crc_are_refused(self):
        for data in (png()[:-10], png()[:42] + b"\x00" + png()[43:]):
            with self.subTest(size=len(data)):
                self.cover.write_bytes(data)
                with self.assertRaises(ValueError):
                    tagger.process(self.manifest)

    def test_real_jpeg_cover(self):
        jpg = self.directory / "front.jpg"
        subprocess.run(["ffmpeg", "-v", "error", "-i", str(self.cover), "-frames:v", "1", str(jpg)], check=True, capture_output=True)
        result = tagger.process(dict(self.manifest, cover_path=str(jpg)))
        self.assertTrue(result["embedded_cover"])
        self.assertEqual(ID3(self.audio).getall("APIC")[0].mime, "image/jpeg")

    def test_unverified_existing_picture_is_removed(self):
        tags = ID3(self.audio)
        tags.add(APIC(encoding=3, mime="image/png", type=3, desc="video thumbnail", data=png()))
        tags.save(self.audio, v1=0)
        old = packet_hash(self.audio)
        result = tagger.process(dict(self.manifest, cover_path=""))
        self.assertFalse(result["embedded_cover"])
        self.assertEqual(ID3(self.audio).getall("APIC"), [])
        self.assertEqual(packet_hash(self.audio), old)

    def test_tagless_mp3_gets_complete_metadata(self):
        data = self.audio.read_bytes()
        size = 10 + sum(b << shift for b, shift in zip(data[6:10], (21, 14, 7, 0)))
        self.audio.write_bytes(data[size:])
        old = packet_hash(self.audio)
        self.assertTrue(tagger.process(self.manifest)["ok"])
        self.assertEqual(packet_hash(self.audio), old)

    def test_id3v1_only_input_is_fully_migrated(self):
        self.seed_tags()
        data = self.audio.read_bytes()
        size = 10 + sum(b << shift for b, shift in zip(data[6:10], (21, 14, 7, 0)))
        self.audio.write_bytes(data[size:])
        self.assertEqual(self.audio.read_bytes()[-128:-125], b"TAG")
        old = packet_hash(self.audio)
        result = tagger.process(self.manifest)
        self.assertEqual(result["tags"]["artist"], "Opeth")
        self.assertNotEqual(self.audio.read_bytes()[-128:-125], b"TAG")
        self.assertEqual(packet_hash(self.audio), old)

    def test_ape_shadow_tags_are_refused_at_end_and_before_id3v1(self):
        original = self.audio.read_bytes()
        ape = b"APETAGEX" + struct.pack("<IIII", 2000, 32, 0, 0) + b"\x00" * 8
        for trailer in (b"", b"TAG" + b"\x00" * 125):
            self.audio.write_bytes(original + ape + trailer)
            before = self.audio.read_bytes()
            with self.assertRaisesRegex(ValueError, "APEv2"):
                tagger.process(self.manifest)
            self.assertEqual(self.audio.read_bytes(), before)

    def test_symlink_file_and_ancestor_refused(self):
        target = self.directory / "link.mp3"
        target.symlink_to(self.audio)
        with self.assertRaises(ValueError):
            tagger.process(dict(self.manifest, path=str(target)))
        sub = self.directory / "sub"
        sub.mkdir()
        sibling = sub / "audio.mp3"
        shutil.copyfile(self.audio, sibling)
        alias = self.directory / "alias"
        alias.symlink_to(sub, target_is_directory=True)
        with self.assertRaises(ValueError):
            tagger.process(dict(self.manifest, path=str(alias / "audio.mp3")))

    def test_hardlink_refused(self):
        os.link(self.audio, self.directory / "hardlink.mp3")
        with self.assertRaisesRegex(ValueError, "Hard-linked"):
            tagger.process(self.manifest)

    def test_non_mp3_container_refused_even_with_mp3_extension(self):
        fake = self.directory / "fake.mp3"
        subprocess.run(["ffmpeg", "-v", "error", "-f", "lavfi", "-i", "sine=duration=0.1", "-f", "wav", str(fake)], check=True, capture_output=True)
        before = fake.read_bytes()
        with self.assertRaisesRegex(ValueError, "MP3 audio"):
            tagger.process(dict(self.manifest, path=str(fake)))
        self.assertEqual(fake.read_bytes(), before)

    def test_failed_post_write_validation_leaves_original_and_no_temp_files(self):
        before = self.audio.read_bytes()
        with mock.patch.object(tagger, "verify_tags", side_effect=ValueError("intentional validation failure")):
            with self.assertRaises(ValueError):
                tagger.process(self.manifest)
        self.assertEqual(self.audio.read_bytes(), before)
        self.assertFalse(list(self.directory.glob(".lastfminer-tags-*")))

    def test_json_cli_is_machine_readable_and_stderr_only_on_error(self):
        script = Path(__file__).with_name("tagger.py").read_text()
        p = subprocess.run([sys.executable, "-c", script], input=json.dumps(self.manifest), capture_output=True, text=True)
        self.assertEqual(p.returncode, 0, p.stderr)
        self.assertEqual(p.stderr, "")
        self.assertTrue(json.loads(p.stdout)["ok"])
        bad = subprocess.run([sys.executable, "-c", script], input=json.dumps(dict(self.manifest, artist="NA")), capture_output=True, text=True)
        self.assertEqual(bad.returncode, 1)
        self.assertEqual(bad.stdout, "")
        self.assertFalse(json.loads(bad.stderr)["ok"])


if __name__ == "__main__":
    unittest.main()
