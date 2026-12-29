FROM rust:1.85-bookworm AS ledger-core
WORKDIR /src/apps/ledger-core
COPY apps/ledger-core/Cargo.toml apps/ledger-core/Cargo.lock ./
COPY apps/ledger-core/src ./src
RUN cargo build --release

FROM golang:1.26-bookworm AS build
WORKDIR /src/apps/api
COPY apps/api/go.mod apps/api/go.sum ./
RUN go mod download
COPY apps/api ./
COPY --from=ledger-core /src/apps/ledger-core /src/apps/ledger-core
RUN mkdir -p /out && go build -trimpath -o /out/anytime-api ./cmd/api && go build -trimpath -o /out/anytime-worker ./cmd/worker

FROM debian:bookworm-slim
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates && rm -rf /var/lib/apt/lists/* && useradd --system --uid 10001 anytime
COPY --from=build /out/anytime-api /usr/local/bin/anytime-api
COPY --from=build /out/anytime-worker /usr/local/bin/anytime-worker
USER 10001:10001
ENV PORT=4000 DATA_DIR=/tmp/anytime
EXPOSE 4000
ENTRYPOINT ["/usr/local/bin/anytime-api"]
