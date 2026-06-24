# vePFS 文件过期扫描与 TOS 备份 — 技术设计文档

## 1. 整体架构

```
┌─────────────────────────────────────────────────────────────────┐
│                        vepfs-backup 进程                         │
│                                                                   │
│  ┌─────────────┐    ┌──────────────────────────────────────────┐ │
│  │  Scheduler  │───▶│            Backup Engine                 │ │
│  │ (cron/timer)│    │                                          │ │
│  └─────────────┘    │  ┌─────────────┐    ┌────────────────┐  │ │
│                      │  │   Scanner   │    │    Uploader    │  │ │
│  ┌─────────────┐    │  │  Worker Pool│───▶│  Worker Pool   │  │ │
│  │   Config    │───▶│  │  (N goroutine) │  │  (M goroutine) │  │ │
│  │   Loader    │    │  └──────┬──────┘    └───────┬────────┘  │ │
│  └─────────────┘    │         │  有界 channel 队列  │           │ │
│                      │         └────────────────────┘           │ │
│  ┌─────────────┐    │                    │                      │ │
│  │  State DB   │◀───│────────────────────┘                      │ │
│  │  (SQLite)   │    │         (记录备份结果)                      │ │
│  └─────────────┘    └──────────────────────────────────────────┘ │
│                                                                   │
│  ┌─────────────┐                                                  │
│  │   Logger    │  (slog, JSON/text, stdout/file)                  │
│  └─────────────┘                                                  │
└─────────────────────────────────────────────────────────────────┘
         │                                    │
         ▼                                    ▼
  ┌─────────────┐                    ┌────────────────┐
  │  vePFS 挂载点 │                    │  火山引擎 TOS   │
  │ (NFS/POSIX) │                    │   对象存储      │
  └─────────────┘                    └────────────────┘
```

## 2. 模块划分

### 2.1 模块列表

| 包名 | 路径 | 职责 |
|------|------|------|
| `main` | `cmd/vepfs-backup/main.go` | 程序入口，初始化依赖，启动调度 |
| `config` | `internal/config/` | 配置文件加载、环境变量展开、结构体定义 |
| `scheduler` | `internal/scheduler/` | cron/interval 调度，触发扫描任务 |
| `scanner` | `internal/scanner/` | 并发目录遍历，过期判定，生成待上传任务 |
| `uploader` | `internal/uploader/` | TOS 上传（普通/分片），重试，完整性校验 |
| `state` | `internal/state/` | SQLite 状态持久化，幂等性控制 |
| `engine` | `internal/engine/` | 编排 Scanner + Uploader，管理 channel 队列，汇总统计 |
| `logger` | `internal/logger/` | slog 封装，JSON/text 格式，输出目标配置 |
| `tosutil` | `internal/tosutil/` | TOS 客户端初始化，路径生成工具函数 |

### 2.2 模块依赖关系

```
main
 ├── config
 ├── logger
 ├── scheduler
 │    └── engine
 │         ├── scanner
 │         │    └── config
 │         ├── uploader
 │         │    ├── tosutil
 │         │    └── state
 │         └── state
 └── state (初始化 DB)
```

## 3. 核心数据流

### 3.1 一次完整备份流程

```
Scheduler 触发
     │
     ▼
Engine.Run()
     │
     ├─── 为每个配置目录启动 Scanner goroutine
     │         │
     │         │  Scanner Worker Pool (N workers)
     │         │  ┌─────────────────────────────┐
     │         │  │ 1. os.ReadDir(dir)           │
     │         │  │ 2. 遍历 DirEntry             │
     │         │  │    ├─ 是目录 → 检查 exclude_dirs
     │         │  │    │         → 投入目录队列   │
     │         │  │    └─ 是文件 → 检查 exclude_files
     │         │  │              → 检查 mtime 是否过期
     │         │  │              → 查询 StateDB 是否已备份
     │         │  │              → 过期且未备份 → 投入 fileQueue
     │         │  └─────────────────────────────┘
     │         │
     │         ▼  fileQueue (有界 channel, 容量=queue_size)
     │
     ├─── Uploader Worker Pool (M workers)
     │         │
     │         │  ┌─────────────────────────────┐
     │         │  │ 1. 从 fileQueue 取任务        │
     │         │  │ 2. 生成 TOS key (路径映射)    │
     │         │  │ 3. 上传文件                   │
     │         │  │    ├─ size ≤ 100MB → PutObject│
     │         │  │    └─ size > 100MB → MultipartUpload
     │         │  │ 4. 校验 ETag/CRC              │
     │         │  │ 5. 写入 StateDB (成功)         │
     │         │  │ 6. 若 delete_after_backup=true │
     │         │  │    → 删除源文件                │
     │         │  │ 7. 失败 → 指数退避重试 (max 3) │
     │         │  └─────────────────────────────┘
     │
     └─── Engine 等待所有 worker 完成
               │
               ▼
         输出本次扫描统计日志
```

### 3.2 增量扫描逻辑

```
file_path + mtime → 查 StateDB
    │
    ├─ 记录存在 且 backed_at > mtime  → 跳过（已备份且未修改）
    ├─ 记录存在 且 backed_at ≤ mtime  → 重新备份（文件有更新）
    └─ 记录不存在                     → 执行备份
```

## 4. 关键数据结构

### 4.1 配置结构体

```go
type Config struct {
    TOS         TOSConfig         `yaml:"tos"`
    Scan        ScanConfig        `yaml:"scan"`
    Directories []DirectoryConfig `yaml:"directories"`
    Logging     LoggingConfig     `yaml:"logging"`
}

type TOSConfig struct {
    Endpoint  string `yaml:"endpoint"`
    Region    string `yaml:"region"`
    AccessKey string `yaml:"access_key"`
    SecretKey string `yaml:"secret_key"`
    Bucket    string `yaml:"bucket"`
}

type ScanConfig struct {
    Schedule          string `yaml:"schedule"`           // cron 或 "@every 1h"
    ScanConcurrency   int    `yaml:"scan_concurrency"`   // 默认 8
    UploadConcurrency int    `yaml:"upload_concurrency"` // 默认 4
    QueueSize         int    `yaml:"queue_size"`         // 默认 1000
    Incremental       bool   `yaml:"incremental"`
    StateDB           string `yaml:"state_db"`
}

type DirectoryConfig struct {
    Path               string   `yaml:"path"`
    ExpireDays         int      `yaml:"expire_days"`
    DeleteAfterBackup  bool     `yaml:"delete_after_backup"`
    TOSPrefix          string   `yaml:"tos_prefix"`
    MaxDepth           int      `yaml:"max_depth"`
    ExcludeFiles       []string `yaml:"exclude_files"`
    ExcludeDirs        []string `yaml:"exclude_dirs"`
}
```

### 4.2 扫描任务结构体

```go
// Scanner 产出、投入 fileQueue 的任务单元
type FileTask struct {
    SourcePath string          // vePFS 上的绝对路径
    Info       fs.FileInfo     // 文件元信息（含 mtime、size）
    DirConfig  DirectoryConfig // 所属目录的配置
}
```

### 4.3 StateDB 表结构

```sql
CREATE TABLE backup_records (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    source_path TEXT    NOT NULL UNIQUE,  -- vePFS 文件绝对路径
    tos_key     TEXT    NOT NULL,         -- TOS 对象 key
    file_size   INTEGER NOT NULL,
    mtime       INTEGER NOT NULL,         -- Unix 时间戳（源文件 mtime）
    backed_at   INTEGER NOT NULL,         -- Unix 时间戳（备份完成时间）
    deleted     INTEGER NOT NULL DEFAULT 0 -- 源文件是否已删除
);

CREATE INDEX idx_source_path ON backup_records(source_path);
```

### 4.4 统计信息结构体

```go
type RunStats struct {
    StartTime      time.Time
    EndTime        time.Time
    ScannedFiles   int64
    ExpiredFiles   int64
    UploadedFiles  int64
    UploadedBytes  int64
    SkippedFiles   int64  // 增量跳过
    FailedFiles    int64
    DeletedFiles   int64
}
```

## 5. TOS 路径映射规则

```
配置：
  path:       "/mnt/vepfs/logs"
  tos_prefix: "backup/logs"

源文件路径：  /mnt/vepfs/logs/2024/01/app.log
相对路径：    2024/01/app.log
TOS key：    backup/logs/2024/01/app.log

---

配置：
  path:       "/mnt/vepfs/data"
  tos_prefix: ""   （空，保持原路径）

源文件路径：  /mnt/vepfs/data/archive/file.zip
TOS key：    mnt/vepfs/data/archive/file.zip  （去掉开头的 /）
```

## 6. 错误处理与重试策略

```
上传失败
  │
  ├─ 第 1 次重试：等待 1s
  ├─ 第 2 次重试：等待 2s
  ├─ 第 3 次重试：等待 4s
  └─ 超过最大重试次数
       │
       ├─ 记录错误日志（含文件路径、错误原因）
       ├─ FailedFiles 计数 +1
       └─ 继续处理下一个文件（不中断整体任务）
```

## 7. 项目目录结构

```
vepfs-backup-tos/
├── cmd/
│   └── vepfs-backup/
│       └── main.go                # 程序入口
├── internal/
│   ├── config/
│   │   ├── config.go              # 配置结构体定义
│   │   └── loader.go              # YAML 加载 + 环境变量展开
│   ├── engine/
│   │   ├── engine.go              # 编排 Scanner + Uploader
│   │   └── stats.go               # 统计信息
│   ├── scanner/
│   │   ├── scanner.go             # 并发目录遍历主逻辑
│   │   ├── filter.go              # 文件/目录排除规则匹配
│   │   └── expiry.go              # 过期时间判断
│   ├── uploader/
│   │   ├── uploader.go            # 上传 worker pool
│   │   ├── multipart.go           # 分片上传
│   │   └── checksum.go            # 完整性校验
│   ├── state/
│   │   ├── db.go                  # SQLite 初始化、连接管理
│   │   └── record.go              # 备份记录 CRUD
│   ├── scheduler/
│   │   └── scheduler.go           # cron/interval 调度
│   ├── tosutil/
│   │   ├── client.go              # TOS 客户端初始化
│   │   └── pathutil.go            # TOS key 路径生成
│   └── logger/
│       └── logger.go              # slog 封装
├── configs/
│   └── config.example.yaml        # 配置文件示例
├── deploy/
│   ├── systemd/
│   │   └── vepfs-backup.service   # systemd 服务单元文件
│   └── docker/
│       ├── Dockerfile
│       └── docker-compose.yml
├── go.mod
├── go.sum
└── README.md
```

## 8. 部署方案

### 8.1 ECS 直接运行（systemd）

```
/usr/local/bin/vepfs-backup          ← 编译好的二进制
/etc/vepfs-backup/config.yaml        ← 配置文件
/var/lib/vepfs-backup/state.db       ← 状态数据库
/var/log/vepfs-backup/               ← 日志目录（可选）
```

systemd 服务配置为 `Type=simple`，`Restart=on-failure`，开机自启。

### 8.2 容器部署（Docker）

```
挂载点：
  -v /mnt/vepfs:/mnt/vepfs          ← vePFS 挂载目录（只读）
  -v /etc/vepfs-backup:/config      ← 配置文件目录
  -v /var/lib/vepfs-backup:/data    ← 状态数据库持久化

环境变量：
  TOS_ACCESS_KEY=...
  TOS_SECRET_KEY=...
```

镜像基于 `scratch` 或 `alpine:3.20`，Go 静态编译，镜像体积 < 20MB。

## 9. 依赖清单

| 依赖 | 版本约束 | 用途 |
|------|----------|------|
| `github.com/volcengine/ve-tos-golang-sdk` | v2.x | TOS 对象存储操作 |
| `github.com/robfig/cron/v3` | v3.x | cron 调度 |
| `gopkg.in/yaml.v3` | v3.x | YAML 配置解析 |
| `modernc.org/sqlite` | v1.x | 纯 Go SQLite，状态持久化 |
| Go 标准库 `log/slog` | Go 1.21+ | 结构化日志 |
| Go 标准库 `os`, `path/filepath`, `io/fs` | — | 文件系统操作 |
