import json
import os
import posixpath
import shutil
import sys
import tarfile
from pathlib import Path

SCRATCH_VARIABLES = ("HOME", "TMPDIR", "HF_HOME", "XDG_CACHE_HOME")
THREAD_VARIABLES = ("OMP_NUM_THREADS", "MKL_NUM_THREADS", "RAYON_NUM_THREADS")
MODEL_FILES = ("config.json", "model.safetensors")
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
BUILD_KEYS = ("build_id", "version_id", "version_sha256")


def cpu_limit():
    try:
        quota, period = Path("/sys/fs/cgroup/cpu.max").read_text().split()
        return max(1, int(quota) // int(period))
    except (OSError, ValueError):
        return os.cpu_count() or 1


def scratch(out):
    folder = out / "scratch"
    folder.mkdir(exist_ok=True)
    os.environ.update(
        dict.fromkeys(SCRATCH_VARIABLES, str(folder)),
        **dict.fromkeys(THREAD_VARIABLES, str(cpu_limit())),
        HF_HUB_OFFLINE="1",
        HF_MODULES_CACHE="/dev/null/hf-modules",
        TORCH_FORCE_WEIGHTS_ONLY_LOAD="1",
    )
    return folder


def extract(archive, dest):
    with open(archive, "rb") as file:
        gzipped = file.read(2) == b"\x1f\x8b"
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


def read_build(path):
    try:
        build = json.loads(path.read_bytes())
    except (OSError, ValueError):
        build = None
    if not (isinstance(build, dict) and all(isinstance(build.get(key), str) for key in BUILD_KEYS)):
        raise ValueError(f"build.json is not an object of string {', '.join(BUILD_KEYS)}")
    return {key: build[key] for key in BUILD_KEYS}


def reason(failure):
    lines = str(failure).strip().splitlines()
    return lines[0][:MAX_REASON_LENGTH] if lines else type(failure).__name__


def run(convert):
    job_in, job_out = map(Path, sys.argv[1:3] if len(sys.argv) > 2 else ("/in", "/out"))
    work = scratch(job_out)
    try:
        build = read_build(job_in / "build.json")
        convert(extract(job_in / "archive", work / "model"), job_out, build)
        result = {"state": "ready"}
    except Exception as failure:
        result = {"state": "failed", "reason": reason(failure)}
    finally:
        shutil.rmtree(work, ignore_errors=True)
    (job_out / "result.json").write_text(json.dumps(result, separators=(",", ":")))
