import json
import pickle
import subprocess
import sys
import tarfile
import tempfile
import unittest
from pathlib import Path

import numpy
import onnx
import onnxruntime
from tokenizers import Tokenizer
from tokenizers.models import WordLevel
from transformers import BertConfig, BertModel, LlamaConfig, LlamaForSequenceClassification, PreTrainedTokenizerFast

SCRIPT = Path(__file__).parents[1] / "kourou_export" / "onnx_runtime.py"
IMAGE_COMMAND = [sys.executable, "-I", "-m", "kourou_export.onnx_runtime"]
LOCAL_COMMAND = [sys.executable, "-I", str(SCRIPT)]
TINY = {"vocab_size": 100, "hidden_size": 32, "num_hidden_layers": 1, "num_attention_heads": 2, "intermediate_size": 37, "max_position_embeddings": 64}
TINY_BERT = BertConfig(**TINY)
SEQUENCE = 8
BAD_BUILD = "build.json is not an object of string build_id, version_id, version_sha256"
BUILD = {"build_id": "build-1", "version_id": "version-1", "version_sha256": "ab" * 32}
TINY_RESNET = {"model_type": "resnet", "embedding_size": 8, "hidden_sizes": [8, 8, 8, 8], "depths": [1, 1, 1, 1]}


class Payload:
    def __init__(self, code):
        self.code = code

    def __reduce__(self):
        return exec, (self.code,)


def remote_code_backbone(payload):
    auto_map = {"AutoConfig": "evil.EvilConfig", "AutoBackbone": "evil.EvilBackbone"}
    return {
        "config.json": json.dumps({"model_type": "evilnet", "auto_map": auto_map}).encode(),
        "evil.py": payload.encode(),
    }


def pickle_backbone(payload):
    index = {"metadata": {}, "weight_map": {"embedder.embedder.convolution.weight": "weights.dat"}}
    return {
        "config.json": json.dumps(TINY_RESNET).encode(),
        "pytorch_model.bin.index.json": json.dumps(index).encode(),
        "weights.dat": pickle.dumps(Payload(payload)),
    }


class OnnxRuntimeExport(unittest.TestCase):
    def folder(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        return Path(tmp.name)

    def write(self, files):
        folder = self.folder()
        for name, content in files.items():
            (folder / name).write_bytes(content)
        return folder

    def job(self, top="", files=None, network=None, mode="w:gz", build=json.dumps(BUILD), **config):
        root = self.folder()
        model = root / "model"
        (network or BertModel(TINY_BERT)).save_pretrained(model, safe_serialization=True)
        settings = json.loads((model / "config.json").read_text()) | config
        (model / "config.json").write_text(json.dumps(settings))
        for name, content in (files or {}).items():
            (model / name).unlink() if content is None else (model / name).write_bytes(content)
        (root / "in").mkdir()
        (root / "out").mkdir()
        if build is not None:
            (root / "in" / "build.json").write_text(build)
        with tarfile.open(root / "in" / "archive", mode) as tar:
            tar.add(model, arcname=top or ".")
        return root

    def export(self, root, command=IMAGE_COMMAND, env=None):
        done = subprocess.run([*command, root / "in", root / "out"], env=env, capture_output=True, text=True)
        self.assertEqual(done.returncode, 0, done.stderr)
        return json.loads((root / "out" / "result.json").read_text())

    def assert_answers(self, model):
        session = onnxruntime.InferenceSession(model)
        feed = {i.name: numpy.ones((1, SEQUENCE), dtype=numpy.int64) for i in session.get_inputs()}
        self.assertLessEqual({"input_ids", "attention_mask"}, feed.keys())
        hidden = session.run(None, feed)[0]
        self.assertEqual(hidden.shape, (1, SEQUENCE, TINY_BERT.hidden_size))

    def test_an_accepted_archive_exports_to_one_onnx_file_that_answers_and_names_its_build(self):
        layouts = (
            ("files at the root, image command", "", IMAGE_COMMAND, None),
            ("files under one top folder, local command with an empty environment", "model", LOCAL_COMMAND, {}),
        )
        for layout, top, command, env in layouts:
            with self.subTest(layout):
                root = self.job(top)
                self.assertEqual(self.export(root, command, env), {"state": "ready"})
                self.assertEqual({p.name for p in (root / "out").iterdir()}, {"model.onnx", "result.json"})
                self.assert_answers(str(root / "out" / "model.onnx"))
                stamps = {e.key: e.value for e in onnx.load(root / "out" / "model.onnx").metadata_props if e.key.startswith("kourou.")}
                self.assertEqual(stamps, {f"kourou.{key}": value for key, value in BUILD.items()})

    def test_a_classifier_with_no_pad_token_id_exports_with_its_tokenizer(self):
        tokenizer = PreTrainedTokenizerFast(tokenizer_object=Tokenizer(WordLevel({"<pad>": 0, "a": 1}, unk_token="<pad>")), pad_token="<pad>")
        files = self.folder()
        tokenizer.save_pretrained(files)
        network = LlamaForSequenceClassification(LlamaConfig(**TINY, num_key_value_heads=2))
        root = self.job(network=network, files={p.name: p.read_bytes() for p in files.iterdir()})
        self.assertEqual(self.export(root), {"state": "ready"})

    def test_a_bad_job_fails_with_a_short_reason(self):
        long_name = "A" * 1000
        jobs = (
            ("unknown architecture", {"architectures": ["UnknownNet"]}, "unknown architecture 'UnknownNet'"),
            ("architectures not a list", {"architectures": "BertModel"}, "config.json: architectures is not a list of class names"),
            ("architecture not a model class", {"architectures": ["pipeline"]}, "unknown architecture 'pipeline'"),
            ("long value", {"architectures": [long_name]}, f"unknown architecture '{long_name}"[:200]),
            ("bzip2 archive the check never reads", {"mode": "w:bz2"}, None),
            ("no weights", {"files": {"model.safetensors": None}}, "missing model.safetensors"),
            ("no build.json", {"build": None}, BAD_BUILD),
            ("build.json not JSON", {"build": "{"}, BAD_BUILD),
            ("build.json not an object", {"build": json.dumps(list(BUILD.values()))}, BAD_BUILD),
            ("build.json with a non-string value", {"build": json.dumps(BUILD | {"version_id": 7})}, BAD_BUILD),
        )
        for case, settings, reason in jobs:
            with self.subTest(case):
                root = self.job(**settings)
                result = self.export(root)
                self.assertEqual(result["state"], "failed")
                self.assertEqual(result["reason"], reason or result["reason"])
                self.assertLessEqual(len(result["reason"]), 200)
                self.assertFalse((root / "out" / "model.onnx").exists())

    def test_custom_code_named_by_the_config_never_runs(self):
        marker = self.folder() / "imported"
        code = self.write({"evil.py": f"open({str(marker)!r}, 'w').close()\n".encode()})
        root = self.job(auto_map={"AutoConfig": f"{code}--evil.EvilConfig", "AutoModel": f"{code}--evil.EvilModel"})
        self.export(root)
        self.assertFalse(marker.exists())

    def test_a_nested_backbone_load_never_runs_archive_code(self):
        variants = (
            ("remote code", remote_code_backbone, {"trust_remote_code": True}),
            ("pickle", pickle_backbone, {"weights_only": False, "use_safetensors": False}),
        )
        for variant, backbone, backbone_kwargs in variants:
            with self.subTest(variant):
                marker = self.folder() / "ran"
                root = self.job(
                    model_type="detr",
                    architectures=["DetrForObjectDetection"],
                    use_timm_backbone=False,
                    use_pretrained_backbone=True,
                    backbone=str(self.write(backbone(f"open({str(marker)!r}, 'w').close()\n"))),
                    backbone_config=None,
                    backbone_kwargs=backbone_kwargs,
                )
                result = self.export(root, LOCAL_COMMAND, env={})
                self.assertFalse(marker.exists())
                self.assertEqual(result["state"], "failed")


if __name__ == "__main__":
    unittest.main()
