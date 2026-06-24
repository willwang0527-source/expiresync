# vePFS 文件过期扫描与 TOS 备份 — 需求文档

## 概述

开发一个服务，定期扫描火山引擎 vePFS 文件存储中指定目录的文件，根据文件最后修改时间（mtime）判断是否过期，将过期文件备份到火山引擎对象存储 TOS 的指定存储桶中。

## 功能需求

### FR-1: 文件过期判定

- 过期判定标准：文件的最后修改时间（mtime）距当前时间超过配置的阈值
- 过期阈值按目录独立配置，不同目录可设置不同的过期天数
- 支持多个目录同时监控

### FR-2: 目录扫描

- 扫描 vePFS 挂载点下的特定目录（vePFS 通过 NFS/POSIX 接口挂载到 ECS）
- 支持递归扫描子目录，支持配置最大扫描深度 `max_depth`（0 表示不限制）
- 扫描频率可配置（支持 cron 表达式或固定间隔）
- 支持文件级排除规则（如按后缀、按文件名模式排除）
- 支持目录级排除规则（整个子目录跳过，不再递归进入）
- 扫描 worker 数量可独立配置（`scan_concurrency`，与上传并发数分开控制）

### FR-3: 备份到 TOS

- 将过期文件上传到指定的 TOS 存储桶
- 路径策略可配置：
  - 默认保持原路径结构（如 vePFS 上 `/data/logs/app.log` → TOS 上 `<prefix>/data/logs/app.log`）
  - 支持手动指定目标目录前缀
- 支持大文件分片上传
- 上传失败时支持重试机制

### FR-4: 备份后处理

- 备份后是否删除原文件**可配置**（per-directory 粒度）
  - `delete_after_backup: true` — 上传成功后删除源文件
  - `delete_after_backup: false` — 仅备份，不删除源文件
- 删除前需确认上传成功（校验文件完整性，如 MD5/CRC 校验）

### FR-5: 配置管理

- 使用 YAML 配置文件，支持以下配置项：
  - TOS 连接信息（endpoint, access_key, secret_key, bucket）
  - 扫描目录列表及每个目录的独立配置：
    - 目录路径
    - 过期天数
    - 是否删除源文件
    - TOS 目标路径前缀
    - 文件级排除规则（glob 模式）
    - 目录级排除规则（glob 模式，匹配则跳过整个子目录）
    - 最大扫描深度
  - 扫描调度配置（cron 表达式或间隔秒数）
  - 扫描并发数（`scan_concurrency`，默认 8）
  - 上传并发数（`upload_concurrency`，默认 4）
  - 扫描与上传之间的任务队列容量（`queue_size`，默认 1000）
  - 日志级别

### FR-6: 日志与监控

- 结构化日志输出（JSON 格式），便于日志采集
- 记录关键事件：扫描开始/结束、文件上传成功/失败、文件删除
- 统计信息：每次扫描的文件数、上传文件数、上传总大小、失败数
- 支持输出到标准输出和日志文件

## 非功能需求

### NFR-1: 可靠性

- 上传失败支持指数退避重试（最大重试 3 次）
- 异常中断后重启可继续处理（幂等性 — 已上传文件不重复上传）
- 扫描期间文件被修改时跳过该文件

### NFR-2: 性能

- 扫描使用并发 worker pool 处理目录层级，`scan_concurrency` 可配置（默认 8）
  - 每个子目录作为独立任务投入队列，多个 goroutine 并行执行 `readdir`
  - 使用 `os.ReadDir` 批量获取目录项（含 DirEntry），减少单次网络 RPC 次数
  - 避免使用 `filepath.Walk`（串行），改用并发目录遍历
- 支持增量扫描模式：本地持久化已备份文件状态（SQLite），跳过已处理文件，大幅降低后续扫描开销
- 扫描与上传之间使用有界 channel 作为任务队列，队列满时扫描自动阻塞（背压控制），防止内存无限增长
- 上传并发数 `upload_concurrency` 独立配置（默认 4）
- 大文件（>100MB）使用分片上传
- 整体流式处理，不一次性将所有文件列表加载到内存

### NFR-3: 安全

- TOS 凭证支持从环境变量或配置文件读取
- 配置文件中的敏感信息支持从环境变量引用
- 日志中不输出凭证信息

### NFR-4: 部署

- 支持在 ECS 上直接运行（systemd 服务）
- 同时提供容器化部署方案（Dockerfile + docker-compose）
- 配置文件通过 volume 挂载

## 技术选型

- **语言**: Go（高性能、并发友好、编译为单二进制易部署）
- **TOS SDK**: 火山引擎官方 Go SDK（`github.com/volcengine/ve-tos-golang-sdk`）
- **调度**: 内置 cron 调度器（`github.com/robfig/cron/v3`）
- **配置**: YAML（`gopkg.in/yaml.v3`）
- **日志**: 结构化日志（`log/slog` — Go 标准库）
- **状态持久化**: SQLite（`modernc.org/sqlite` — 纯 Go，无 CGO 依赖）

## 配置文件示例

```yaml
tos:
  endpoint: "tos-cn-beijing.volces.com"
  region: "cn-beijing"
  access_key: "${TOS_ACCESS_KEY}"  # 支持环境变量引用
  secret_key: "${TOS_SECRET_KEY}"
  bucket: "my-backup-bucket"

scan:
  schedule: "0 2 * * *"   # 每天凌晨 2 点执行
  scan_concurrency: 8      # 目录扫描并发 worker 数
  upload_concurrency: 4    # 文件上传并发数
  queue_size: 1000         # 扫描与上传之间的任务队列容量
  incremental: true        # 开启增量扫描，跳过已备份文件
  state_db: "/var/lib/vepfs-backup/state.db"  # 状态数据库路径

directories:
  - path: "/mnt/vepfs/logs"
    expire_days: 30
    delete_after_backup: true
    tos_prefix: "backup/logs"
    max_depth: 5           # 最大扫描深度，0 表示不限制
    exclude_files:
      - "*.tmp"
      - ".hidden_*"
    exclude_dirs:          # 整个目录跳过
      - "skip-dir"
      - "tmp_*"

  - path: "/mnt/vepfs/data/archive"
    expire_days: 90
    delete_after_backup: false
    tos_prefix: ""         # 保持原路径
    max_depth: 0
    exclude_files: []
    exclude_dirs: []

logging:
  level: "info"            # debug, info, warn, error
  output: "stdout"         # stdout 或文件路径
  format: "json"           # json 或 text
```

## 用户故事

1. **作为运维工程师**，我希望能配置多个 vePFS 目录的过期策略，使不同业务目录有独立的归档周期。
2. **作为运维工程师**，我希望过期文件自动备份到 TOS，减少手动操作和人为失误。
3. **作为运维工程师**，我希望备份完成后可选择自动清理源文件，释放 vePFS 存储空间。
4. **作为运维工程师**，我希望通过日志和统计了解每次备份的执行情况和结果。
5. **作为运维工程师**，我希望服务可以在 ECS 上直接运行，也可以用容器部署，灵活适配不同环境。
6. **作为运维工程师**，我希望在文件量很大时扫描依然高效，不会因为串行 stat 导致任务耗时过长。
7. **作为运维工程师**，我希望程序异常重启后，已备份的文件不会重复上传，节省带宽和 TOS 费用。
