FROM python:3.12-slim
ENV PYTHONUNBUFFERED=1 PYTHONDONTWRITEBYTECODE=1
WORKDIR /app
COPY requirements.txt .
RUN pip install --no-cache-dir -r requirements.txt
COPY together_server ./together_server
RUN useradd -r -u 10001 together && mkdir /data && chown together /data
USER together
ENV TOGETHER_DATA_DIR=/data
EXPOSE 8080
# One worker on purpose: the login rate limiter is in-memory. Threads handle concurrency.
CMD ["gunicorn", "--bind", "0.0.0.0:8080", "--workers", "1", "--threads", "8", "together_server.app:create_app()"]
