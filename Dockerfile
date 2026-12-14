FROM golang:1.23-bookworm AS build
WORKDIR /src
COPY . .
RUN CGO_ENABLED=0 go build -ldflags="-s -w" -o /out/modbus-simulator ./cmd/simulator

FROM debian:bookworm-slim
RUN mkdir -p /data
COPY --from=build /out/modbus-simulator /usr/local/bin/modbus-simulator
EXPOSE 6868 5020
ENTRYPOINT ["modbus-simulator", "--http", "0.0.0.0:6868", "--data", "/data/simulator-data.json"]
