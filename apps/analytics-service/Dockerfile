FROM python:3.12-slim

RUN apt-get update \
    && apt-get install -y --no-install-recommends openjdk-17-jdk-headless postgresql-client procps \
    && rm -rf /var/lib/apt/lists/*

WORKDIR /opt/anytime
COPY apps/analytics-service/requirements.txt apps/analytics-service/requirements-processing.txt ./
RUN pip install --no-cache-dir "setuptools<81" wheel \
    && PIP_NO_BUILD_ISOLATION=1 pip install --no-cache-dir -r requirements-processing.txt
COPY apps/analytics-service/src ./src
ENV JAVA_HOME=/usr/lib/jvm/java-17-openjdk-amd64 \
    PYTHONPATH=/opt/anytime/src \
    PYTHONDONTWRITEBYTECODE=1 \
    PYTHONUNBUFFERED=1
USER 65532:65532
ENTRYPOINT ["python3"]
