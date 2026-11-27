FROM python:3.14-slim
COPY probe.py /probe.py
USER 65534
ENTRYPOINT ["python3", "-I", "/probe.py"]
