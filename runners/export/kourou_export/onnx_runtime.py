import inspect
import json
import os
import tempfile
from pathlib import Path

from kourou_export.common import run

MODEL = "model.onnx"


def task(model_dir):
    import transformers
    from optimum.exporters.tasks import TasksManager

    architectures = json.loads((model_dir / "config.json").read_text()).get("architectures")
    if not (isinstance(architectures, list) and architectures and isinstance(architectures[0], str)):
        raise ValueError("config.json: architectures is not a list of class names")
    model_class = getattr(transformers, architectures[0], None)
    if not (inspect.isclass(model_class) and issubclass(model_class, transformers.PreTrainedModel)):
        raise ValueError(f"unknown architecture {architectures[0]!r}")
    return TasksManager.infer_task_from_model(model_class)


def convert(model_dir, out):
    from optimum.exporters.onnx import main_export
    from optimum.onnx.utils import check_model_uses_external_data

    exported = Path(tempfile.mkdtemp())
    main_export(
        str(model_dir),
        exported,
        task=task(model_dir),
        monolith=True,
        local_files_only=True,
        trust_remote_code=False,
        do_validation=False,
    )
    if not (exported / MODEL).is_file():
        raise ValueError("model exports to several ONNX files, not supported yet")
    # shortcut: no external-data builds, so a model over 2 GB fails until a card needs one
    if check_model_uses_external_data(exported / MODEL):
        raise ValueError("model needs ONNX external data (over 2 GB), not supported yet")
    os.replace(exported / MODEL, out / MODEL)


if __name__ == "__main__":
    run(convert)
