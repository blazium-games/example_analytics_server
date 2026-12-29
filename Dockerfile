# syntax=docker/dockerfile:1
FROM golang:1.26.12-bookworm AS server
WORKDIR /src
COPY go.mod ./
COPY main.go ./
RUN CGO_ENABLED=0 go build -o /server .

FROM debian:bookworm-slim
RUN apt-get update && apt-get install -y --no-install-recommends \
    ca-certificates wget \
    && rm -rf /var/lib/apt/lists/*
COPY --from=server /server /server
COPY scripts/smoke.sh /smoke.sh
RUN chmod +x /smoke.sh
EXPOSE 8091
HEALTHCHECK --interval=10s --timeout=3s --retries=5 CMD wget -qO- http://127.0.0.1:8091/health || exit 1
ENTRYPOINT ["/server"]
CMD ["-addr", "0.0.0.0:8091", "-data", "/data"]
