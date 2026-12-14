# Modbus RTU Simulator (Go)

Simulator slave Modbus TCP berbasis Go (zero external runtime dependency) dengan Web UI realtime via SSE. Terinspirasi dari `DNP3-RTU-SIMULATOR` namun dirancang khusus untuk protokol dan semantik Modbus TCP.

## Fitur Utama

- **Server Modbus TCP Penuh**: Mendukung `FC01`, `FC02`, `FC03`, `FC04`, `FC05`, `FC06`, `FC0F`, `FC10`, dan `FC16` (Mask Write Register).
- **Multi-Unit ID (Virtual Slaves)**: Simulasikan banyak RTU / meter (`unit_id` 1..247) pada satu port TCP.
- **Tipe Data & Word Order**: `bool`, `dbi` (2-bit status), `uint16`, `int16`, `uint32`, `int32`, `float32`, `uint64`, `int64`, `float64` dengan pilihan endian `ABCD`, `CDAB`, `BADC`, `DCBA` serta scaling linier (`scale`, `offset`).
- **Switchgear & Interlock Lokal/Remote**: Dukungan kontrol 1 alamat maupun 2 alamat (Open/Close terpisah), waktu tempuh `INTERMEDIATE 00` -> `OPEN/CLOSE`, pulsa reset otomatis, dan penolakan kontrol master (`Exception 0x04` atau `0x06`) saat mode `Lokal`.
- **Injeksi Gangguan Modbus**: Exception per tag (`0x02`, `0x03`, `0x04`, `0x06`), kebijakan alamat kosong (`zero` kompatibel poller berbasis chunk vs `exception_02`), delay respons, packet drop berkala, dan mode offline.
- **Peta Memori Hex & Inspektor Frame**: Matriks memori live (`0x`, `1x`, `3x`, `4x`) dengan sorotan hit Master TX/RX serta dekoder frame MBAP + PDU hex.
- **Export / Import JSON**: Mendukung format konfigurasi simulator maupun import langsung daftar address dari database poller.

## Menjalankan

```bash
go run ./cmd/simulator --http 0.0.0.0:8080
```

Atau dengan Docker (Web UI di port `6868`, Modbus TCP di `5020`):

```bash
CGO_ENABLED=0 go build -ldflags="-s -w" -o modbus-simulator ./cmd/simulator
DOCKER_BUILDKIT=0 docker compose up -d --build
```

| Argumen | Default | Keterangan |
|---|---|---|
| `--http` | `0.0.0.0:8080` | Alamat web console |
| `--data` | `simulator-data.json` | Berkas penyimpanan state otomatis |
| `--port` | `0` | Kunci port Modbus TCP (`0` = ikut pengaturan UI, default `5020`) |
| `--seed` | `""` | Seed awal dari berkas JSON export |
