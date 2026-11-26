import io
import json
import os
import struct
import subprocess
import sys
import tarfile
import tempfile
import unittest

import check

CONFIG = b'{"architectures": ["Net"]}'


def safetensors(header, data_len):
    raw = json.dumps(header).encode()
    return struct.pack("<Q", len(raw)) + raw + b"\0" * data_len


MODEL = safetensors({"w": {"dtype": "F32", "shape": [2], "data_offsets": [0, 8]}}, 8)


def entry(name, data=b"", kind=tarfile.REGTYPE, link=""):
    info = tarfile.TarInfo(name)
    info.type = kind
    info.linkname = link
    info.size = len(data) if kind == tarfile.REGTYPE else 0
    return info, data


def archive(*entries, gz=False, end=True):
    buf = io.BytesIO()
    tar = tarfile.open(fileobj=buf, mode="w:gz" if gz else "w", format=tarfile.GNU_FORMAT)
    for info, data in entries:
        tar.addfile(info, io.BytesIO(data) if info.isreg() else None)
    if end:
        tar.close()
    return buf.getvalue()


def model(config=CONFIG, weights=MODEL, *extra):
    return archive(entry("config.json", config), entry("model.safetensors", weights), *extra)


def tensors(header, data_len):
    return model(CONFIG, safetensors(header, data_len))


def verdict(raw):
    return check.check(io.BufferedReader(io.BytesIO(raw)))


class Trickle(io.RawIOBase):
    def __init__(self, raw):
        self.raw = io.BytesIO(raw)

    def readable(self):
        return True

    def readinto(self, buffer):
        data = self.raw.read(1)
        buffer[: len(data)] = data
        return len(data)


class AcceptedTest(unittest.TestCase):
    def test_a_safe_archive_with_a_config_and_safetensors_weights_is_accepted(self):
        cases = {
            "tar at the root": model(),
            "tar.gz at the root": archive(entry("config.json", CONFIG), entry("model.safetensors", MODEL), gz=True),
            "names prefixed with ./": archive(entry("./", kind=tarfile.DIRTYPE), entry("./config.json", CONFIG), entry("./model.safetensors", MODEL)),
            "one top folder": archive(entry("mymodel", kind=tarfile.DIRTYPE), entry("mymodel/config.json", CONFIG), entry("mymodel/model.safetensors", MODEL), gz=True),
            "an extra non-pickle file": model(CONFIG, MODEL, entry("tokenizer.json", b"not even json")),
        }
        for name, raw in cases.items():
            with self.subTest(name):
                self.assertEqual(verdict(raw), {"state": "accepted"})


    def test_a_tar_gz_arriving_one_byte_at_a_time_is_accepted(self):
        raw = archive(entry("config.json", CONFIG), entry("model.safetensors", MODEL), gz=True)
        self.assertEqual(check.check(io.BufferedReader(Trickle(raw))), {"state": "accepted"})


class RefusedTest(unittest.TestCase):
    def test_an_unsafe_or_broken_archive_is_refused_naming_why(self):
        good = {"dtype": "F32", "shape": [2], "data_offsets": [0, 8]}
        sparse, _ = entry("holes.dat", b"")
        sparse.type = tarfile.GNUTYPE_SPARSE
        cases = {
            "symlink": (model(CONFIG, MODEL, entry("evil", kind=tarfile.SYMTYPE, link="/etc/passwd")), 'unsafe archive: "evil"'),
            "hardlink": (model(CONFIG, MODEL, entry("evil", kind=tarfile.LNKTYPE, link="config.json")), 'unsafe archive: "evil"'),
            "device": (model(CONFIG, MODEL, entry("dev", kind=tarfile.CHRTYPE)), 'unsafe archive: "dev"'),
            "FIFO": (model(CONFIG, MODEL, entry("fifo", kind=tarfile.FIFOTYPE)), 'unsafe archive: "fifo"'),
            "sparse": (model(CONFIG, MODEL, (sparse, b"")), 'unsafe archive: "holes.dat"'),
            "absolute path": (model(CONFIG, MODEL, entry("/etc/cron.d/x", b"x")), 'unsafe archive: "/etc/cron.d/x"'),
            "dot-dot path": (model(CONFIG, MODEL, entry("a/../../x", b"x")), 'unsafe archive: "a/../../x"'),
            "duplicate name": (model(CONFIG, MODEL, entry("./config.json", CONFIG)), 'unsafe archive: "config.json"'),
            "not a tar": (b"PK\x03\x04 a zip, not a tar" * 40, "not a valid tar or tar.gz archive"),
            "truncated gzip": (archive(entry("config.json", CONFIG), entry("model.safetensors", MODEL), gz=True)[:-20], "not a valid tar or tar.gz archive"),
            "tar cut at a member boundary": (archive(entry("config.json", CONFIG), entry("model.safetensors", MODEL), entry("README", b"x"), end=False), "not a valid tar or tar.gz archive"),
            "tar cut inside its end blocks": (model()[: len(archive(entry("config.json", CONFIG), entry("model.safetensors", MODEL), end=False)) + 100], "not a valid tar or tar.gz archive"),
            "missing config.json": (archive(entry("model.safetensors", MODEL)), "missing config.json"),
            "missing model.safetensors": (archive(entry("config.json", CONFIG)), "missing model.safetensors"),
            "wrong-case Config.json": (archive(entry("Config.json", CONFIG), entry("model.safetensors", MODEL)), "missing config.json"),
            "config.json not JSON": (model(b"{nope"), "config.json: not valid JSON"),
            "config.json not an object": (model(b"[1, 2]"), "config.json: not a JSON object"),
            "config.json over 1 MiB": (model(b" " * (1024 * 1024) + b"{}"), "config.json: over 1 MiB"),
            "pickle file": (model(CONFIG, MODEL, entry("extra/pytorch_model.BIN", b"x")), 'pickle file: "extra/pytorch_model.BIN"'),
            "header length past the file": (model(CONFIG, struct.pack("<Q", 1000) + b"{}"), "model.safetensors: header length past the end of the file"),
            "header not a JSON object": (model(CONFIG, safetensors([1], 0)), "model.safetensors: header is not a JSON object"),
            "bad __metadata__": (tensors({"__metadata__": {"k": 1}, "w": good}, 8), "model.safetensors: __metadata__"),
            "unknown dtype": (tensors({"w": dict(good, dtype="F128")}, 8), 'model.safetensors: tensor "w" has an unknown dtype'),
            "length not matching shape": (tensors({"w": dict(good, shape=[3])}, 8), 'model.safetensors: tensor "w" size does not match its shape and dtype'),
            "gap in offsets": (tensors({"a": good, "b": dict(good, data_offsets=[9, 17])}, 17), 'model.safetensors: gap before tensor "b"'),
            "overlap": (tensors({"a": good, "b": dict(good, data_offsets=[4, 12])}, 12), 'model.safetensors: tensor "b" overlaps another'),
            "ends past the data": (tensors({"head.weight": good}, 4), 'model.safetensors: tensor "head.weight" ends past the data'),
            "data not reaching the member end": (tensors({"w": good}, 12), "model.safetensors: tensors do not reach the end of the file"),
            "no tensors": (tensors({"__metadata__": {"k": "v"}}, 0), "model.safetensors: no tensors"),
            "more than 10000 entries": (model(CONFIG, MODEL, *[entry(f"f{i}", b"") for i in range(10_000)]), "unsafe archive: more than 10000 entries"),
        }
        for name, (raw, reason) in cases.items():
            with self.subTest(name):
                got = verdict(raw)
                self.assertEqual(got["state"], "refused")
                self.assertIn(reason, got["reason"])


class ReasonTest(unittest.TestCase):
    def test_a_hostile_value_is_escaped_and_cut(self):
        hostile = "\x00\x1b[31m\n" + "A" * 10_000
        got = verdict(tensors({hostile: {"dtype": "F128", "shape": [2], "data_offsets": [0, 8]}}, 8))
        self.assertEqual(got["state"], "refused")
        self.assertNotIn("A" * 65, got["reason"])
        self.assertFalse(any(ord(c) < 0x20 or ord(c) == 0x7F for c in got["reason"]), got["reason"])


class MainTest(unittest.TestCase):
    def test_main_writes_the_verdict_of_in_archive_to_out_verdict_json_and_exits_0(self):
        script = os.path.join(os.path.dirname(os.path.abspath(__file__)), "check.py")
        cases = {
            '{"state":"accepted"}': model(),
            '{"state":"refused","reason":"not a valid tar or tar.gz archive"}': b"",
        }
        for want, raw in cases.items():
            with self.subTest(want), tempfile.TemporaryDirectory() as job:
                job_in, job_out = os.path.join(job, "in"), os.path.join(job, "out")
                os.mkdir(job_in)
                os.mkdir(job_out)
                with open(os.path.join(job_in, "archive"), "wb") as f:
                    f.write(raw)
                run = subprocess.run([sys.executable, "-I", script, job_in, job_out], stdin=subprocess.DEVNULL, capture_output=True)
                self.assertEqual(run.returncode, 0, run.stderr)
                with open(os.path.join(job_out, "verdict.json")) as f:
                    self.assertEqual(f.read(), want)


if __name__ == "__main__":
    unittest.main()
