import json
import os
import posixpath
import shutil
import sys
import tarfile
from pathlib import Path

SCRATCH_VARIABLES = ("HOME", "TMPDIR", "HF_HOME", "XDG_CACHE_HOME")
MODEL_FILES = ("config.json", "model.safetensors")
# Plain-data tokenizer files, needed for example when a classifier's config has no pad_token_id.
TOKENIZER_FILES = (
    "tokenizer.json",
    "tokenizer_config.json",
    "special_tokens_map.json",
    "added_tokens.json",
    "vocab.txt",
    "vocab.json",
    "merges.txt",
    "tokenizer.model",
    "spiece.model",
    "sentencepiece.bpe.model",
)
MAX_REASON_LENGTH = 200


def scratch(out):
    folder = out / "scratch"
    folder.mkdir(exist_ok=True)
    os.environ.update(
        dict.fromkeys(SCRATCH_VARIABLES, str(folder)),
        HF_HUB_OFFLINE="1",
        HF_MODULES_CACHE="/dev/null/hf-modules",
        TORCH_FORCE_WEIGHTS_ONLY_LOAD="1",
    )
    return folder


def extract(archive, dest):
    # Read as the check does, never by tarfile's format guess, so the export opens the archive the check accepted.
    with open(archive, "rb") as file:
        gzipped = file.read(2) == b"\x1f\x8b"
    # Only named plain-data files at the model root reach the disk, so a config cannot point a nested load at archive code.
    with tarfile.open(archive, "r:gz" if gzipped else "r:") as tar:
        members = {posixpath.normpath(m.name): m for m in tar if m.isreg()}
        configs = [n for n in members if posixpath.basename(n) == "config.json"]
        root = posixpath.dirname(min(configs, key=len)) if configs else ""
        for name in MODEL_FILES + TOKENIZER_FILES:
            member = members.get(posixpath.join(root, name))
            if member is None:
                if name in MODEL_FILES:
                    raise ValueError(f"missing {name}")
                continue
            member.name = name
            tar.extract(member, dest, filter="data")
    return dest


def reason(failure):
    lines = str(failure).strip().splitlines()
    return lines[0][:MAX_REASON_LENGTH] if lines else type(failure).__name__


def run(convert):
    job_in, job_out = map(Path, sys.argv[1:3] if len(sys.argv) > 2 else ("/in", "/out"))
    work = scratch(job_out)
    try:
        convert(extract(job_in / "archive", work / "model"), job_out)
        result = {"state": "ready"}
    except Exception as failure:
        result = {"state": "failed", "reason": reason(failure)}
    finally:
        shutil.rmtree(work, ignore_errors=True)
    (job_out / "result.json").write_text(json.dumps(result, separators=(",", ":")))
