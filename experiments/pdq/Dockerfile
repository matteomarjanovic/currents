FROM python:3.12-slim AS build
RUN apt-get update && apt-get install -y --no-install-recommends g++ && rm -rf /var/lib/apt/lists/*
RUN pip wheel --no-cache-dir --wheel-dir /wheels pdqhash==0.2.10 Pillow==12.2.0 numpy==2.4.4 pillow-heif==1.3.0

FROM python:3.12-slim
COPY --from=build /wheels /wheels
RUN pip install --no-cache-dir --no-index --find-links=/wheels pdqhash Pillow numpy pillow-heif && rm -rf /wheels
COPY worker.py /worker.py
USER 65534
CMD ["python", "-B", "-u", "/worker.py"]
