# vePFS 文件过期扫描与 TOS 备份 — 实现任务列表

## Task 1: 初始化 Go 项目结构
- [ ] 创建 `go.mod`（模块名 `github.com/vepfs-backup-tos`）
- [ ] 创建所有包目录骨架（cmd、internal 各子包）
- [ ] 创建各包的占位 `.go` 文件

## Task 2: 实现 config 模块
- [ ] `internal/config/config.go` — 所有配置结构体定义
- [ ] `internal/config/loader.go` — YAML 加载、环境变量展开（`${VAR}` 语法）
- [ ] 配置校验逻辑（必填项检查、数值合法性）

## Task 3: 实现 logger 模块
- [ ] `internal/logger/logger.go` — slog 封装
- [ ] 支持 JSON / text 两种格式
- [ ] 支持输出到 stdout 或指定文件路径
- [ ] 提供全局 logger 获取函数

## Task 4: 实现 state 模块
- [ ] `internal/state/db.go` — SQLite 初始化、表创建、连接管理
- [ ] `internal/state/record.go` — 备份记录 CRUD（查询/插入/更新）
- [ ] 幂等性检查：根据 source_path + mtime 判断是否需要重新备份

## Task 5: 实现 tosutil 模块
- [ ] `internal/tosutil/client.go` — TOS 客户端初始化
- [ ] `internal/tosutil/pathutil.go` — TOS key 路径生成（prefix + 原路径 两种模式）

## Task 6: 实现 scanner 模块
- [ ] `internal/scanner/scanner.go` — 并发 worker pool 目录遍历主逻辑
- [ ] `internal/scanner/filter.go` — 文件级/目录级 glob 排除规则匹配
- [ ] `internal/scanner/expiry.go` — 基于 mtime 的过期判定

## Task 7: 实现 uploader 模块
- [ ] `internal/uploader/uploader.go` — 上传 worker pool，普通上传（≤100MB）
- [ ] `internal/uploader/multipart.go` — 分片上传（>100MB）
- [ ] `internal/uploader/checksum.go` — 上传后完整性校验（ETag 比对）
- [ ] 指数退避重试（最大 3 次）
- [ ] 上传成功后按配置决定是否删除源文件

## Task 8: 实现 engine 模块
- [ ] `internal/engine/engine.go` — 编排 Scanner + Uploader，管理有界 channel 队列
- [ ] `internal/engine/stats.go` — 统计信息收集与日志输出

## Task 9: 实现 scheduler 模块
- [ ] `internal/scheduler/scheduler.go` — cron 表达式调度（robfig/cron）
- [ ] 支持 `@every <duration>` 固定间隔格式
- [ ] 防止任务重叠执行（上一次未完成时跳过本次触发）

## Task 10: 实现 main 入口
- [ ] `cmd/vepfs-backup/main.go` — 解析命令行参数（`-config` 指定配置文件路径）
- [ ] 初始化所有依赖（logger、state DB、TOS client）
- [ ] 启动 scheduler
- [ ] 监听 SIGINT/SIGTERM，优雅退出（等待当前任务完成）

## Task 11: 配置示例文件
- [ ] `configs/config.example.yaml` — 完整注释的配置文件示例

## Task 12: 部署文件
- [ ] `deploy/systemd/vepfs-backup.service` — systemd 服务单元文件
- [ ] `deploy/docker/Dockerfile` — 多阶段构建，基于 scratch/alpine
- [ ] `deploy/docker/docker-compose.yml` — 含 volume 挂载配置

## Task 13: README.md
- [ ] 功能简介
- [ ] 快速开始
- [ ] 配置说明
- [ ] ECS 部署指南
- [ ] Docker 部署指南
- [ ] 构建说明
