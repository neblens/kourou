import gzip
import json
import math
import posixpath
import sys
import tarfile
import zlib

MAX_ENTRIES = 10_000
MAX_CONFIG_SIZE = 1024 * 1024
MAX_HEADER_SIZE = 100_000_000
MAX_VALUE_LENGTH = 64
PICKLE_SUFFIXES = (".bin", ".pt", ".pth", ".pkl", ".ckpt")
DTYPE_SIZES = {
    "BOOL": 1, "U8": 1, "I8": 1, "F8_E5M2": 1, "F8_E4M3": 1,
    "I16": 2, "U16": 2, "F16": 2, "BF16": 2,
    "I32": 4, "U32": 4, "F32": 4,
    "F64": 8, "I64": 8, "U64": 8,
}
ENTRY_KINDS = {
    tarfile.SYMTYPE: "a symlink",
    tarfile.LNKTYPE: "a hardlink",
    tarfile.CHRTYPE: "a device",
    tarfile.BLKTYPE: "a device",
    tarfile.FIFOTYPE: "a FIFO",
    tarfile.GNUTYPE_SPARSE: "a sparse file",
}
INVALID_JSON = object()


class Refused(Exception):
    pass


def quote(value):
    return json.dumps(value[:MAX_VALUE_LENGTH])


def check(stream):
    try:
        archive(stream)
    except Refused as refusal:
        return {"state": "refused", "reason": str(refusal)}
    except (tarfile.TarError, EOFError, OSError, zlib.error):
        return {"state": "refused", "reason": "not a valid tar or tar.gz archive"}
    return {"state": "accepted"}


class Terminated(tarfile.TarInfo):
    @classmethod
    def fromtarfile(cls, tar):
        try:
            return super().fromtarfile(tar)
        except (tarfile.EmptyHeaderError, tarfile.TruncatedHeaderError):
            raise tarfile.ReadError("archive cut off before its end blocks") from None


class Rejoined:
    def __init__(self, head, stream):
        self.head = head
        self.stream = stream

    def read(self, size):
        if not self.head:
            return self.stream.read(size)
        data, self.head = self.head[:size], self.head[size:]
        return data


def archive(stream):
    head = stream.read(2)
    rejoined = Rejoined(head, stream)
    source = gzip.GzipFile(fileobj=rejoined) if head == b"\x1f\x8b" else rejoined
    names = set()
    top = None
    single_top = True
    problems = {}
    with tarfile.open(fileobj=source, mode="r|", tarinfo=Terminated) as tar:
        for count, member in enumerate(tar, 1):
            if count > MAX_ENTRIES:
                raise Refused(f"unsafe archive: more than {MAX_ENTRIES} entries")
            name = safe_name(member)
            if name == "." and member.isdir():
                continue
            if name in names:
                raise Refused(f"unsafe archive: {quote(name)} appears twice")
            names.add(name)
            if top is None:
                top = name.split("/")[0] if "/" in name or member.isdir() else ""
            single_top = single_top and top != "" and (name == top or name.startswith(top + "/"))
            if not member.isreg():
                continue
            if name.lower().endswith(PICKLE_SUFFIXES):
                raise Refused(f"pickle file: {quote(name)}")
            base = name.removeprefix(top + "/") if top else name
            if base in ("config.json", "model.safetensors") and posixpath.dirname(name) in ("", top):
                validate = config if base == "config.json" else weights
                problems[name] = validate(tar.extractfile(member), member.size)
    while source.read(1 << 20):
        pass
    root = top + "/" if top and single_top else ""
    for required in ("config.json", "model.safetensors"):
        if root + required not in problems:
            raise Refused(f"missing {required}")
        if problems[root + required]:
            raise Refused(f"broken file: {required}: {problems[root + required]}")


def safe_name(member):
    raw = member.name
    while raw.startswith("./"):
        raw = raw[2:]
    if member.issparse() or not (member.isreg() or member.isdir()):
        raise Refused(f"unsafe archive: {quote(raw)} is {ENTRY_KINDS.get(member.type, 'not a regular file or directory')}")
    if raw.startswith("/") or ".." in raw.split("/"):
        raise Refused(f"unsafe archive: {quote(raw)} leaves the archive")
    return posixpath.normpath(raw)


def config(file, size):
    if size > MAX_CONFIG_SIZE:
        return "over 1 MiB"
    parsed = parse_json(file.read())
    if parsed is INVALID_JSON:
        return "not valid JSON"
    if not isinstance(parsed, dict):
        return "not a JSON object"
    return None


def weights(file, size):
    if size < 8:
        return "shorter than its 8-byte header length"
    header_size = int.from_bytes(file.read(8), "little")
    if header_size > MAX_HEADER_SIZE:
        return "header length over 100 MB"
    if 8 + header_size > size:
        return "header length past the end of the file"
    header = parse_json(file.read(header_size))
    if not isinstance(header, dict):
        return "header is not a JSON object"
    metadata = header.pop("__metadata__", {})
    if not isinstance(metadata, dict) or not all(isinstance(v, str) for v in metadata.values()):
        return "__metadata__ is not a map of strings to strings"
    if not header:
        return "no tensors"
    spans = []
    for name, tensor in header.items():
        problem = tensor_problem(tensor)
        if problem:
            return f"tensor {quote(name)} {problem}"
        spans.append((*tensor["data_offsets"], name))
    return layout_problem(sorted(spans), size - 8 - header_size)


def tensor_problem(tensor):
    if not isinstance(tensor, dict):
        return "is not a JSON object"
    dtype = tensor.get("dtype")
    if not isinstance(dtype, str) or dtype not in DTYPE_SIZES:
        return "has an unknown dtype"
    shape = tensor.get("shape")
    if not isinstance(shape, list) or not all(is_int(d) and d >= 0 for d in shape):
        return "has an invalid shape"
    offsets = tensor.get("data_offsets")
    if not isinstance(offsets, list) or len(offsets) != 2 or not all(is_int(o) for o in offsets):
        return "has invalid data_offsets"
    if offsets[1] - offsets[0] != math.prod(shape) * DTYPE_SIZES[dtype]:
        return "size does not match its shape and dtype"
    return None


def layout_problem(spans, data_size):
    end = 0
    for begin, stop, name in spans:
        if begin < end:
            return f"tensor {quote(name)} overlaps another"
        if begin > end:
            return f"gap before tensor {quote(name)}"
        if stop > data_size:
            return f"tensor {quote(name)} ends past the data"
        end = stop
    if end != data_size:
        return "tensors do not reach the end of the file"
    return None


def is_int(value):
    return isinstance(value, int) and not isinstance(value, bool)


def parse_json(raw):
    try:
        return json.loads(raw)
    except (ValueError, RecursionError):
        return INVALID_JSON


def main():
    job_in, job_out = sys.argv[1:3] if len(sys.argv) > 2 else ("/in", "/out")
    with open(posixpath.join(job_in, "archive"), "rb") as stream:
        verdict = check(stream)
    with open(posixpath.join(job_out, "verdict.json"), "w") as out:
        json.dump(verdict, out, separators=(",", ":"))


if __name__ == "__main__":
    main()
