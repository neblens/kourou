FROM python:3.14-slim
WORKDIR /src
COPY onnxruntime/requirements.txt onnxruntime/
RUN pip install --no-cache-dir --require-hashes --extra-index-url https://download.pytorch.org/whl/cpu -r onnxruntime/requirements.txt
COPY pyproject.toml ./
COPY kourou_export kourou_export/
RUN pip install --no-cache-dir --no-deps --no-build-isolation .
USER 65534
ENTRYPOINT ["python3", "-I", "-m", "kourou_export.onnx_runtime"]
