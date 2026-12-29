FROM python:3.12-slim
ENV PYTHONDONTWRITEBYTECODE=1 PYTHONUNBUFFERED=1
WORKDIR /service
COPY apps/risk-service/requirements.txt ./
RUN pip install --no-cache-dir -r requirements.txt && useradd --system --uid 10002 anytime
COPY apps/risk-service/src ./src
USER 10002:10002
EXPOSE 4100
CMD ["python", "-m", "uvicorn", "src.main:app", "--host", "0.0.0.0", "--port", "4100"]
