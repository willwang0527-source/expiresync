# expiresync 用户手册

## 目录

- [1. 概述](#1-概述)
- [2. 系统要求](#2-系统要求)
- [3. 安装部署](#3-安装部署)
- [4. 配置说明](#4-配置说明)
- [5. 运行模式](#5-运行模式)
- [6. Web UI](#6-web-ui)
- [7. 日志与监控](#7-日志与监控)
- [8. 常见问题](#8-常见问题)
- [9. 版本历史](#9-版本历史)

---

## 1. 概述

expiresync 是一个文件过期扫描与对象存储备份工具，定期扫描 vePFS（或其他 NFS 挂载的文件系统）中的文件，将超过指定时间的文件自动备份到对象存储。

**核心功能：**
- 按目录独立配置过期阈值
- 支持 mtime / atime / ctime 三种时间基准
- 并发扫描 + 并发上传，大文件自动分片
- 增量模式：已备份未修改的文件不重复上传
- 支持火山引擎 TOS 和 S3 兼容协议（Ceph RGW、MinIO、阿里云 OSS）
- dry-run 模式：先预览再执行
- 内嵌 Web UI：Dashboard、文件列表、日志查看、手动启停任务

---

## 2. 系统要求

| 项目 | 要求 |
|------|------|
| 操作系统 | Linux x86_64（ECS 部署） |
| 文件系统 | vePFS / WekaFS / 任何 NFS 挂载目录 |
| 对象存储 | 火山引擎 TOS 或 S3 兼容存储（Ceph RGW、MinIO、阿里云 OSS） |
| 磁盘空间 | 二进制 14MB + 状态数据库（按文件数增长，百万文件约 100MB） |
| 内存 | 最低 64MB，推荐 256MB+ |
| 网络 | ECS 能访问对象存储 endpoint；Web UI 需浏览器能访问 ECS |

---

## 3. 安装部署

### 3.1 获取安装包

将 `expiresync-deploy-v1.5.tar.gz` 上传到 ECS：

```bash
scp expiresync-deploy-v1.5.tar.gz root@10.0.1.100:/tmp/
```

### 3.2 解压安装

```bash
ssh root@10.0.1.100

# 创建安装目录
mkdir -p /opt/expiresync
cd /opt/expiresync

# 解压
tar -xzf /tmp/expiresync-deploy-v1.5.tar.gz

# 重命名二进制文件
mv expiresync-linux-v1.5 expiresync

# 赋予执行权限
chmod +x expiresync

# 验证安装
./expiresync --help
```

**运行效果：**

```
Usage of ./expiresync:
  -config string
    	path to YAML configuration file (default "config.yaml")
  -dry-run
    	scan and list files that would be backed up, without uploading or deleting
  -run-once
    	run one backup cycle immediately and exit
  -web string
    	start web UI on this address (e.g. :8080)
```

### 3.3 编写配置文件

```bash
# 从模板创建配置
cp configs/config.example.yaml config.yaml

# 编辑配置
vi config.yaml
```

---

## 4. 配置说明

### 4.1 完整配置示例（对接 Ceph S3）

```yaml
storage:
  type: "s3"
  endpoint: "http://10.0.1.50:7480"
  region: "default"
  access_key: "ABCDEFGHIJKLMNOP"
  secret_key: "1234567890abcdefghijklmnopqrstuv"
  bucket: "expiresync"
  path_style: true

scan:
  schedule: "0 2 * * *"
  scan_concurrency: 8
  upload_concurrency: 4
  queue_size: 1000
  incremental: true
  state_db: "expiresync-state.db"

directories:
  - path: "/mnt/vepfs/logs"
    expire_days: 30
    time_field: "mtime"
    delete_after_backup: true
    prefix: "backup/logs"
    max_depth: 0
    exclude_files:
      - "*.tmp"
      - "*.partial"
    exclude_dirs:
      - ".git"
      - "tmp_*"

  - path: "/mnt/vepfs/data"
    expire_days: 90
    time_field: "mtime"
    delete_after_backup: false
    prefix: "backup/data"
    max_depth: 0
    exclude_files: []
    exclude_dirs: []

logging:
  level: "info"
  output: "/var/log/expiresync.log"
  format: "json"
```

### 4.2 对接火山引擎 TOS

```yaml
storage:
  type: "tos"
  endpoint: "tos-cn-beijing.volces.com"
  region: "cn-beijing"
  access_key: "your-ak"
  secret_key: "your-sk"
  bucket: "my-bucket"
```

### 4.3 对接阿里云 OSS（S3 兼容模式）

```yaml
storage:
  type: "s3"
  endpoint: "https://oss-cn-hangzhou.aliyuncs.com"
  region: "cn-hangzhou"
  access_key: "your-ak"
  secret_key: "your-sk"
  bucket: "my-oss-bucket"
  path_style: false
```

### 4.4 对接 MinIO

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

### 4.5 配置参数详解

#### storage 段

| 参数 | 类型 | 必填 | 说明 |
|------|------|:---:|------|
| `type` | string | 是 | `"tos"` 或 `"s3"` |
| `endpoint` | string | 是 | 对象存储服务端地址 |
| `region` | string | 是 | 区域标识 |
| `access_key` | string | 是 | 访问密钥 ID |
| `secret_key` | string | 是 | 访问密钥 Secret |
| `bucket` | string | 是 | 目标存储桶 |
| `path_style` | bool | 否 | Ceph/MinIO 需设为 `true`，默认 `false` |

#### scan 段

| 参数 | 类型 | 默认值 | 说明 |
|------|------|--------|------|
| `schedule` | string | 必填 | cron 表达式（5 或 6 字段）或 `@every 1h`、`@daily` |
| `scan_concurrency` | int | 8 | 目录扫描并发数 |
| `upload_concurrency` | int | 4 | 文件上传并发数 |
| `queue_size` | int | 1000 | 扫描与上传之间的缓冲队列容量 |
| `incremental` | bool | false | 开启增量模式，跳过已备份文件 |
| `state_db` | string | `expiresync-state.db` | SQLite 状态库路径（自动创建） |

#### directories 段（数组，每项独立配置）

| 参数 | 类型 | 默认值 | 说明 |
|------|------|--------|------|
| `path` | string | 必填 | 监控目录绝对路径 |
| `expire_days` | int | 必填 | 文件过期天数（最小 1） |
| `time_field` | string | `"mtime"` | 时间基准：`mtime`、`atime`、`ctime` |
| `delete_after_backup` | bool | false | 备份成功后是否删除源文件 |
| `prefix` | string | `""` | 对象存储 key 前缀，空则保持原路径 |
| `max_depth` | int | 0 | 最大递归深度，0 表示不限制 |
| `exclude_files` | []string | [] | 文件名 glob 排除规则 |
| `exclude_dirs` | []string | [] | 目录名 glob 排除规则 |

#### logging 段

| 参数 | 类型 | 默认值 | 说明 |
|------|------|--------|------|
| `level` | string | `"info"` | `debug`、`info`、`warn`、`error` |
| `output` | string | `"stdout"` | `"stdout"` 或文件绝对路径 |
| `format` | string | `"json"` | `"json"` 或 `"text"` |

### 4.6 time_field 说明

| 值 | 含义 | 何时更新 |
|------|------|----------|
| `mtime` | 内容最后修改时间 | 写入文件内容 |
| `atime` | 最后访问时间 | 读取文件（需挂载时未禁用 atime） |
| `ctime` | 元数据变化时间 | chmod、chown、rename 等操作 |

> **注意：** 使用 `atime` 前确认 NFS 挂载未使用 `noatime` 选项。`relatime`（Linux 默认）对天级别精度足够。

### 4.7 cron 表达式示例

| 表达式 | 含义 |
|--------|------|
| `0 2 * * *` | 每天凌晨 2:00 |
| `0 */6 * * *` | 每 6 小时 |
| `0 0 * * 0` | 每周日 0:00 |
| `@daily` | 每天午夜 |
| `@hourly` | 每小时 |
| `@every 30m` | 每 30 分钟 |

---

## 5. 运行模式

### 5.1 dry-run 模式（预览，推荐首次使用）

只扫描列出待备份文件，不做任何修改：

```bash
cd /opt/expiresync
./expiresync -config config.yaml -dry-run
```

**运行效果：**

```
[dry-run] Scanning expired files...
──────────────────────────────────────────────────────────────
  /mnt/vepfs/logs/app/2024-12-01.log                            15.2 MB  mtime=2024-12-01
  /mnt/vepfs/logs/app/2024-12-02.log                            12.8 MB  mtime=2024-12-02
  /mnt/vepfs/logs/nginx/access.log.20241215                      8.5 MB  mtime=2024-12-15 [will delete]
  /mnt/vepfs/data/archive/model-v3.tar.gz                        2.30 GB  mtime=2025-03-10

──────────────────────────────────────────────────────────────
[dry-run] Total files:       48
[dry-run] Total size:        7.0 GB
[dry-run] Will delete:       45
──────────────────────────────────────────────────────────────
```

### 5.2 run-once 模式（执行一次）

确认 dry-run 结果无误后，执行一次实际备份：

```bash
./expiresync -config config.yaml -run-once
```

**运行效果（日志输出）：**

```json
{"time":"2026-06-25T02:00:01Z","level":"INFO","msg":"expiresync starting","config":"config.yaml","storage_type":"s3"}
{"time":"2026-06-25T02:00:01Z","level":"INFO","msg":"run-once mode: executing single backup cycle"}
{"time":"2026-06-25T02:00:01Z","level":"INFO","msg":"engine: run started"}
{"time":"2026-06-25T02:00:01Z","level":"INFO","msg":"uploader: uploading","file":"/mnt/vepfs/logs/app/2024-12-01.log","size":15938560,"key":"backup/logs/app/2024-12-01.log"}
{"time":"2026-06-25T02:00:02Z","level":"INFO","msg":"uploader: backed up","file":"/mnt/vepfs/logs/app/2024-12-01.log","size":15938560,"key":"backup/logs/app/2024-12-01.log","mtime":"2024-12-01T10:30:00Z","etag":"\"a1b2c3d4e5f6...\""}
{"time":"2026-06-25T02:00:02Z","level":"INFO","msg":"uploader: deleted source file","file":"/mnt/vepfs/logs/app/2024-12-01.log"}
```

**大文件分片上传效果：**

```json
{"level":"INFO","msg":"storage/s3: multipart upload starting","key":"backup/data/model.tar.gz","size_bytes":5860276058,"size_human":"5.46 GB","total_parts":183}
{"level":"INFO","msg":"storage/s3: part uploaded","key":"backup/data/model.tar.gz","part":1,"total_parts":183,"progress":"0.5%","speed":"85.3 MB/s"}
{"level":"INFO","msg":"storage/s3: part uploaded","key":"backup/data/model.tar.gz","part":2,"total_parts":183,"progress":"1.1%","speed":"92.1 MB/s"}
...
{"level":"INFO","msg":"storage/s3: multipart upload completing","key":"backup/data/model.tar.gz","total_time":"1m5s","avg_speed":"87.2 MB/s"}
```

**任务完成汇总：**

```json
{"level":"INFO","msg":"engine: run completed","duration":"1m5s","uploaded_files":48,"uploaded_bytes":7516192768,"deleted_files":45,"failed_files":0,"skipped_files":0}
```

### 5.3 Web 模式（推荐日常使用）

启动 Web UI + 定时调度，通过浏览器管理：

```bash
./expiresync -config config.yaml -web :8080
```

浏览器访问 `http://<ECS_IP>:8080`，详见第 6 节。

### 5.4 定时服务模式（CLI，无 Web）

仅按 cron 计划执行，不启动 Web 界面：

```bash
./expiresync -config config.yaml
```

### 5.5 systemd 服务部署

```bash
cp deploy/systemd/expiresync.service /etc/systemd/system/

# 修改 service 文件中的路径
sed -i 's|/usr/local/bin/expiresync|/opt/expiresync/expiresync|' /etc/systemd/system/expiresync.service
sed -i 's|-config /etc/expiresync/config.yaml|-config /opt/expiresync/config.yaml|' /etc/systemd/system/expiresync.service
sed -i 's|WorkingDirectory=.*|WorkingDirectory=/opt/expiresync|' /etc/systemd/system/expiresync.service
sed -i '/EnvironmentFile/d' /etc/systemd/system/expiresync.service

# 如果要启用 Web UI，在 ExecStart 行末尾加上 -web :8080
# sed -i 's|config.yaml|config.yaml -web :8080|' /etc/systemd/system/expiresync.service

systemctl daemon-reload
systemctl enable expiresync
systemctl start expiresync
```

### 5.6 模式优先级

同时传多个 flag 时的优先级：

```
-dry-run  >  -run-once  >  -web  >  默认 cron 模式
```

---

## 6. Web UI

### 6.1 启动方式

```bash
./expiresync -config config.yaml -web :8080
```

浏览器访问 `http://<ECS_IP>:8080`

### 6.2 Dashboard 页面

显示内容：
- 已备份文件数 / 已删除文件数
- 上次执行时间和耗时
- 实时传输进度条（文件名、大小、百分比）
- 操作按钮

操作按钮：
| 按钮 | 功能 |
|------|------|
| Run Now | 立即触发一次备份（不影响 cron 计划） |
| Stop | 停止当前正在进行的任务 |
| Dry-Run | 预览待备份文件（结果显示在 Files 页） |
| Pause/Resume Schedule | 暂停或恢复自动定时调度 |

### 6.3 Files 页面

- 浏览所有已备份文件记录
- 显示源路径、对象 Key、文件大小、备份时间、状态
- 支持分页浏览
- Dry-Run 结果也显示在此页面

### 6.4 Config 页面

- 查看当前运行的完整配置（JSON 格式）
- 当前为只读模式

### 6.5 Logs 页面

- 通过 SSE（Server-Sent Events）实时推送日志
- 自动着色：INFO（蓝）、WARN（黄）、ERROR（红）
- 自动滚动开关
- 保留最近 500 行

> **注意：** 无论 `logging.output` 配置为 stdout 还是文件路径，Web Logs 页面都能正常显示日志。

---

## 7. 日志与监控

### 7.1 查看日志

**通过 Web UI：**
访问 Web 界面的 Logs 标签页即可实时查看。

**日志输出到文件时：**

```bash
# 实时查看
tail -f /var/log/expiresync.log

# 查看最近的错误
grep '"level":"ERROR"' /var/log/expiresync.log

# 查看上传统计
grep 'engine: run completed' /var/log/expiresync.log
```

**日志输出到 stdout 且使用 systemd 时：**

```bash
journalctl -u expiresync -f
journalctl -u expiresync --since today
```

### 7.2 关键日志事件

| 日志消息 | 含义 |
|---------|------|
| `engine: run started` | 一次备份周期开始 |
| `uploader: uploading` | 开始上传某个文件 |
| `storage/s3: part uploaded` | 大文件分片上传进度 |
| `uploader: backed up` | 文件上传成功 |
| `uploader: deleted source file` | 源文件已删除 |
| `uploader: upload failed` | 上传失败（已重试 3 次） |
| `engine: run completed` | 本次备份完成，含统计数据 |

### 7.3 run completed 统计字段

```json
{
  "duration": "1m5s",          // 本次耗时
  "uploaded_files": 48,        // 成功上传文件数
  "uploaded_bytes": 7516192768,// 上传总字节数
  "deleted_files": 45,         // 删除的源文件数
  "failed_files": 0,           // 失败文件数
  "skipped_files": 312         // 增量跳过的文件数
}
```

---

## 8. 常见问题

### Q: 程序异常退出后重新启动，会不会重复上传？

不会。开启 `incremental: true` 后，每个文件上传成功都会记录到 `state.db`。重启后程序会检查数据库，跳过已备份且未修改的文件。

### Q: 上传到一半断了，半成品文件会残留在对象存储吗？

不会。分片上传失败时会自动调用 AbortMultipartUpload 清理已上传的分片。

### Q: Ctrl+C 后程序卡住？

v1.5 已修复。Ctrl+C 后最多等 5 秒自动退出。如果仍卡住，再按一次 Ctrl+C 强制终止。

### Q: 如何修改已部署的配置？

```bash
vi /opt/expiresync/config.yaml
systemctl restart expiresync
```

### Q: 如何新增一个监控目录？

在 `config.yaml` 的 `directories` 数组中添加一项：

```yaml
directories:
  # 已有的...
  - path: "/mnt/vepfs/new-dir"
    expire_days: 60
    time_field: "mtime"
    delete_after_backup: false
    prefix: "backup/new-dir"
    max_depth: 0
    exclude_files: []
    exclude_dirs: []
```

修改后重启服务。

### Q: 如何清空状态数据库重新全量备份？

```bash
systemctl stop expiresync
rm /opt/expiresync/expiresync-state.db
systemctl start expiresync
```

### Q: Ceph S3 报 `SignatureDoesNotMatch` 错误？

检查：
1. `path_style: true` 是否已设置
2. access_key / secret_key 是否正确
3. endpoint 是否包含正确的端口号

### Q: 大文件上传报 `request stream is not seekable`？

v1.5 已修复此问题（使用 `io.SectionReader` 替代 `io.LimitReader`）。请升级到最新版本。

### Q: Web UI 的 Logs 页面没有日志？

确认使用的是 v1.5 版本。旧版本（v1.4）存在日志流未正确接入 SSE 的 bug，v1.5 已修复。

### Q: 如何查看当前有多少文件已备份？

**通过 Web UI：** Dashboard 页面直接显示 Backed Up 数量。

**通过命令行：**

```bash
sqlite3 /opt/expiresync/expiresync-state.db "SELECT COUNT(*) FROM backup_records;"
```

### Q: `-web` 模式启动后会立即执行备份任务吗？

不会。启动后只注册 cron 调度，等到计划时间才执行。如需立即执行：
- Web 界面点击 "Run Now" 按钮
- 或先用 `-run-once` 跑一次

### Q: 性能调优建议？

| 场景 | 调整建议 |
|------|---------|
| 文件数量极多（百万级） | 提高 `scan_concurrency` 到 16-32 |
| 网络带宽充足 | 提高 `upload_concurrency` 到 8-16 |
| 内存有限 | 降低 `queue_size` 到 100-500 |
| 目录层级很深 | 检查是否需要 `max_depth` 限制 |

---

## 9. 版本历史

| 版本 | 发布日期 | 主要变更 |
|------|----------|---------|
| v1.0 | 2026-06-24 | 初始版本：S3+TOS 双后端、传输进度日志、time_field 支持 |
| v1.1 | 2026-06-24 | 新增 dry-run 模式 |
| v1.2 | 2026-06-24 | dry-run 结果打印到终端 stdout |
| v1.3 | 2026-06-24 | 项目重命名为 expireSync |
| v1.4 | 2026-06-25 | 内嵌 Web UI（Dashboard、文件列表、配置、日志） |
| v1.5 | 2026-06-25 | 修复 Web Logs 页面无日志、cron 5 字段兼容、S3 大文件上传、Ctrl+C 超时退出 |

---

## 附录：ECS 部署快速参考卡

```bash
# ── 一键部署（在 ECS 上执行） ──────────────────────────────────
mkdir -p /opt/expiresync && cd /opt/expiresync
tar -xzf /tmp/expiresync-deploy-v1.5.tar.gz
mv expiresync-linux-v1.5 expiresync && chmod +x expiresync

# 编写配置（参考 4.1 节）
vi config.yaml

# 预览
./expiresync -config config.yaml -dry-run

# 试运行
./expiresync -config config.yaml -run-once

# 启动 Web 模式（前台，测试用）
./expiresync -config config.yaml -web :8080

# 安装为 systemd 服务（含 Web UI）
cp deploy/systemd/expiresync.service /etc/systemd/system/
sed -i 's|/usr/local/bin/expiresync|/opt/expiresync/expiresync|' /etc/systemd/system/expiresync.service
sed -i 's|-config /etc/expiresync/config.yaml|-config /opt/expiresync/config.yaml -web :8080|' /etc/systemd/system/expiresync.service
sed -i 's|WorkingDirectory=.*|WorkingDirectory=/opt/expiresync|' /etc/systemd/system/expiresync.service
sed -i '/EnvironmentFile/d' /etc/systemd/system/expiresync.service
systemctl daemon-reload && systemctl enable --now expiresync

# 查看状态
systemctl status expiresync
journalctl -u expiresync -f

# 浏览器访问
# http://<ECS_IP>:8080
```
