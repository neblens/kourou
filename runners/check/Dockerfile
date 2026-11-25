FROM python:3.14-slim
ENV PYTHONDONTWRITEBYTECODE=1
COPY check.py test_check.py /app/
USER 65534
ENTRYPOINT ["python3", "-I", "/app/check.py"]
