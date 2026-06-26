# expireSync

A lightweight, high-performance tool that scans local file systems for expired files and automatically backs them up to object storage.

## Features

- **Multi-backend support** — Volcengine TOS and S3-compatible storage (Ceph RGW, MinIO, Aliyun OSS)
- **Flexible expiry rules** — per-directory configuration with `mtime`, `atime`, or `ctime` as the time basis
- **Concurrent scanning** — parallel directory traversal with configurable worker count, hardlink deduplication
- **Large file handling** — automatic multipart upload (32MB parts) with real-time progress logging
- **Incremental mode** — SQLite-backed state tracking skips already-backed-up files
- **Dry-run mode** — preview what would be backed up, with real-time scan progress and CSV export
- **Web UI** — built-in dashboard with live progress, log streaming, and manual task control
- **Backpressure control** — bounded queue between scanner and uploader prevents memory bloat
- **Post-backup cleanup** — optionally delete source files after successful upload with integrity verification (MD5)
- **Single binary** — statically compiled Go, no dependencies, deploy anywhere

## Quick Start

```bash
# 1. Download and extract
tar -xzf expiresync-deploy-v1.5.tar.gz
mv expiresync-linux-v1.5 expiresync
chmod +x expiresync

# 2. Create config file
cp configs/config.example.yaml config.yaml
# Edit config.yaml with your storage credentials and directory settings

# 3. Preview (dry-run)
./expiresync -config config.yaml -dry-run

# 4. Run once
./expiresync -config config.yaml -run-once

# 5. Run with Web UI
./expiresync -config config.yaml -web :8080
# Open http://<server>:8080 in browser

# 6. Run as a scheduled service (no web)
./expiresync -config config.yaml
```

## Configuration

```yaml
storage:
  type: "s3"                          # "tos" or "s3"
  endpoint: "http://ceph-rgw:7480"    # Object storage endpoint
  region: "default"
  access_key: "your-access-key"
  secret_key: "your-secret-key"
  bucket: "backup-bucket"
  path_style: true                    # Required for Ceph/MinIO

scan:
  schedule: "0 2 * * *"              # Cron expression
  scan_concurrency: 8                 # Directory traversal workers
  upload_concurrency: 4               # Upload workers
  queue_size: 1000                    # Scanner-to-uploader buffer
  incremental: true                   # Skip already-backed-up files
  state_db: "expiresync-state.db"

directories:
  - path: "/mnt/data/logs"
    expire_days: 30                   # Files older than 30 days
    time_field: "mtime"               # mtime | atime | ctime
    delete_after_backup: true
    prefix: "backup/logs"             # Object key prefix
    max_depth: 0                      # 0 = unlimited
    exclude_files: ["*.tmp", "*.partial"]
    exclude_dirs: [".git", "tmp_*"]

logging:
  level: "info"
  output: "stdout"                    # "stdout" or file path
  format: "json"                      # "json" or "text"
```

### Storage Backend Examples

<details>
<summary>Ceph RGW</summary>

```yaml
storage:
  type: "s3"
  endpoint: "http://ceph-rgw.local:7480"
  region: "default"
  access_key: "your-ak"
  secret_key: "your-sk"
  bucket: "backup"
  path_style: true
```
</details>

<details>
<summary>MinIO</summary>

```yaml
storage:
  type: "s3"
  endpoint: "http://minio.local:9000"
  region: "us-east-1"
  access_key: "minioadmin"
  secret_key: "minioadmin"
  bucket: "backup"
  path_style: true
```
</details>

<details>
<summary>Aliyun OSS (S3 compatible)</summary>

```yaml
storage:
  type: "s3"
  endpoint: "https://oss-cn-hangzhou.aliyuncs.com"
  region: "cn-hangzhou"
  access_key: "your-ak"
  secret_key: "your-sk"
  bucket: "my-bucket"
  path_style: false
```
</details>

<details>
<summary>Volcengine TOS</summary>

```yaml
storage:
  type: "tos"
  endpoint: "tos-cn-beijing.volces.com"
  region: "cn-beijing"
  access_key: "your-ak"
  secret_key: "your-sk"
  bucket: "my-bucket"
```
</details>

## Usage

### Dry-run (Preview)

List files that would be backed up without making any changes:

```bash
./expiresync -config config.yaml -dry-run
```

Output (real-time progress during scan, then summary):
```
[dry-run] Scanning... 1247 files found | 156.3 GB

──────────────────────────────────────────────────────────────
[dry-run] Total files:       1247
[dry-run] Total size:        156.3 GB (logical)
[dry-run] Disk usage:        142.8 GB (actual blocks)
[dry-run] Will delete:       820
──────────────────────────────────────────────────────────────
```

For large results (>100 files), a CSV file is saved automatically. Files >100MB are split.

### Run Once

Execute a single backup cycle and exit:

```bash
./expiresync -config config.yaml -run-once
```

### Web UI Mode

Start with built-in web dashboard (includes cron scheduling):

```bash
./expiresync -config config.yaml -web :8080
# Open http://<server>:8080
```

Features: live progress bar, log streaming, manual Run/Stop/Dry-Run buttons, file browser.

### Scheduled Mode (CLI only)

Run continuously, executing backups according to the cron schedule:

```bash
./expiresync -config config.yaml
```

### systemd Service

```bash
cp deploy/systemd/expiresync.service /etc/systemd/system/
systemctl daemon-reload
systemctl enable --now expiresync
```

## Architecture

```
┌─────────────────────────────────────────────────┐
│                 expireSync                        │
│                                                   │
│  Scheduler ──▶ Engine                            │
│                  │                                │
│      ┌───────────┴───────────┐                   │
│      ▼                       ▼                   │
│  Scanner Pool          Uploader Pool             │
│  (N workers)    ──▶    (M workers)               │
│                  │                                │
│          bounded channel                         │
│          (backpressure)                          │
│                                                   │
│  State DB (SQLite) ◀── upload results            │
└─────────────────────────────────────────────────┘
         │                         │
         ▼                         ▼
   Local filesystem         Object Storage
   (NFS/vePFS/WekaFS)      (S3/TOS)
```

## Building from Source

Requirements: Go 1.21+

```bash
# Native build
go build -o expiresync ./cmd/expiresync

# Cross-compile for Linux
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o expiresync-linux ./cmd/expiresync
```

## Project Structure

```
expireSync/
├── cmd/expiresync/main.go        # Entry point
├── internal/
│   ├── config/                   # YAML config loading + validation
│   ├── engine/                   # Orchestration (scanner + uploader)
│   ├── logger/                   # Structured logging (slog)
│   ├── scanner/                  # Concurrent directory traversal
│   ├── scheduler/                # Cron scheduling
│   ├── state/                    # SQLite state persistence
│   ├── storage/                  # ObjectStorage interface + backends
│   └── uploader/                 # Upload workers + retry logic
├── configs/config.example.yaml   # Configuration template
├── deploy/
│   ├── systemd/                  # systemd service file
│   └── docker/                   # Dockerfile + docker-compose
└── docs/user-manual.md           # Full user manual
```

## Dependencies

| Package | Purpose |
|---------|---------|
| [aws-sdk-go-v2](https://github.com/aws/aws-sdk-go-v2) | S3-compatible storage operations |
| [ve-tos-golang-sdk](https://github.com/volcengine/ve-tos-golang-sdk) | Volcengine TOS operations |
| [robfig/cron](https://github.com/robfig/cron) | Cron scheduling |
| [modernc.org/sqlite](https://pkg.go.dev/modernc.org/sqlite) | Pure-Go SQLite (no CGO) |
| [gopkg.in/yaml.v3](https://pkg.go.dev/gopkg.in/yaml.v3) | YAML config parsing |

## License

MIT
