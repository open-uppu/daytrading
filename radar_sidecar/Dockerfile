FROM python:3.12-slim
WORKDIR /app
COPY radar_worker.py /app/radar_worker.py
EXPOSE 8095
CMD ["python", "-u", "/app/radar_worker.py"]
