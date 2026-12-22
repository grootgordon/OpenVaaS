# OpenMPS 独立交付：进度与证据

> 目标全文见 [GOAL-MPS.md](GOAL-MPS.md)。本文件是唯一的进度事实：DoD 勾选、里程碑清单、每项证据。
> 每次开工先读本文件和 `git log` 恢复现场。证据缺失的 DoD 不算完成。

**状态：进行中**（2026-12-22 开工）

## 基线（开工时）

- 基线提交：`b017af1`（仓库改名为 OpenVaaS）
- `make build`、`make vet`、`make test ./... -count=1` 全绿（2026-12-22，macOS 12 / Go 1.27.4 / ffmpeg 5.1.2）
- 本机可用：ffmpeg、ffprobe、redis-server（brew services 已启动）、minio 二进制、mysql 5.7 客户端
- 本机没有 MySQL 服务器；容器运行时为 podman（machine 待启动验证）

## DoD 勾选（详见 GOAL-MPS.md 第 2 节）

- [ ] D1 真实环境跑通
- [ ] D2 故障恢复
- [ ] D3 片源正确性
- [ ] D4 性能基线
- [ ] D5 SDK
- [ ] D6 交付物
- [ ] D7 VOD 底座可用

## 里程碑

### M0 环境与摸底（完成，2026-12-22）

- [x] M0.1 compose 拓扑补 MySQL、Redis、MinIO（worker 可水平扩，`${OPENVAAS_*}` 注入）
- [x] M0.2 现有集成测试在真实 MinIO 上跑通
- [x] M0.3 S3 兼容性摸底清单（寻址方式、签名版本、分片上传、拷贝、列目录）
- [ ] M0.4 云厂商真桶验证：列为用户事项，不阻塞

### M1 公共基座

- [x] M1.1 身份库共用 + VOD 接线 + 引导幂等 + worker 去引导（G-01/G-36）
- [ ] M1.2 MySQL 驱动选择与双迁移脚本 + 构建期 SQL 检查（G-37/G-45）
- [ ] M1.3 Redis 队列分发：分发器/回收器/对账/降级恢复/worker 心跳登记/能力类队列配置（G-43/G-46，7.3–7.6）
- [ ] M1.4 桶按租户命名空间 + RegisterBucket 套件 + 隔离漏洞修复（G-30/G-31）
- [ ] M1.5 限流（429 Throttling + Retry-After）与审计（DescribeOperationLogs）（G-04）
- [ ] M1.6 43 个动作类型化 + 生成器（OpenAPI、Markdown、TS 类型、四语言 SDK、契约快照）（G-05/G-19）
- [ ] M1.7 AK 名称/范围/最后使用时间（G-02）
- [ ] M1.8 作业超时 + 每路输出独立 State/Percent（G-32 部分）
- [ ] M1.9 CLI `ovaas mps` 子命令（等待作业结束）（G-40）

### M2 引擎加固

- [ ] M2.1 9.1 稳定性"必须"项
- [ ] M2.2 9.2 画质"必须"项
- [ ] M2.3 9.4 可观测"必须"项

### M3 交付验收

- [ ] M3.1 D1–D7 逐条演示并留证
- [ ] M3.2 D6 文档（部署、运维手册、快速入门）
- [ ] M3.3 D4 基线报告

## 证据记录

### M0（2026-12-22）

- **M0.1 compose 拓扑**：`deploy/docker-compose.yaml` 含 mysql:5.7（utf8mb4/utf8mb4_bin、healthcheck、
  127.0.0.1:3306）、redis:7（healthcheck、无持久化——队列丢失靠对账）、minio（quay.io/minio/minio，
  Docker Hub 已下架；healthcheck；控制台 9001）。S3 变量统一 `OPENVAAS_S3_*` 且默认指向内置 MinIO；
  `mps-worker` 无宿主端口无 container_name，可 `--scale mps-worker=N`。
  结构校验：python3 yaml 解析 + 断言（services/volumes/healthcheck/profiles）通过。
  **容器内端到端未验证**：本机 podman 的 vfkit 无法启动（macOS 12 / applehv），见"待办 T-1"。
- **M0.2 真实 MinIO 全套测试**：`make test-minio`（scripts/test-minio.sh 起全新 MinIO 127.0.0.1:9900 →
  `OPENVAAS_TEST_S3_ENDPOINT` 指向它 → `go test -p 1 -count=1 ./...`）**全部 ok**（17 个包，含 e2e/mps/vod）。
  单独验证一致性套件：`scripts/test-minio.sh ./pkg/storage/ -run TestStoreConformance -v`，
  输出含 `--- PASS: TestStoreConformance/reals3`。这修掉了 ARCHITECTURE.md 第 11 节"真实对象存储未实测"的 MinIO 部分。
- **M0.3 摸底清单**：`docs/S3-COMPAT.md`。要点：minio-go v7 / SigV4；寻址 path_style 可配（路径式默认），
  区域与 HTTPS 按存储实例配置；未知大小上传走分片；拷贝用 CopyObject；列目录 1000 键分页客户端截断；
  预签名 V4。刻意不用的厂商特有能力与云厂商复核清单（8 项）都在文档里。
- **回归**：`make vet` 干净；`make test`（默认 fs 后端）13 个包全 ok。

### M1.1 身份库共用（2026-12-22）

- 表名中性化（`tenants`/`access_keys`），建表语句挪进 `pkg/identity/migrations/0001_identity_init.sql`
  （迁移名与主库 `0001_init.sql` 区分，共享 schema_migrations 不冲突——为此踩过一个坑，见提交记录）。
- `identity.database` 配置项（MPS 与 VOD 的 Config 均支持）；不配时用服务自己的库。
- 一体化进程 `openvaas serve` 把两个服务指向同一个 `identity.db`。
- `EnsureTenant`/`EnsureAccessKey` 幂等且并发安全（输了插入竞争就回读/回写）。
- `cmd/openmps-worker` 不再执行引导（`bootstrap.disabled`）。
- 测试：`pkg/identity` 新增 `TestSharedIdentityDatabase`（两服务共库互见 + 8 路并发引导收敛）；
  `internal/vod` 与 `internal/e2e` 的测试环境改为 MPS/VOD 共享身份库（D7 回归）。
- 证据：`make test` 与 `make test-minio` 全绿；一体化进程真实冒烟：`openvaas serve` 起后
  `scripts/demo.sh` 完整走通（上传→转码→边缘 HLS MISS/HIT→403→PlayAuth），身份解析正常。

### 待办

- **T-1**：compose 容器端到端验证（需要能跑容器的机器；本机 podman vfkit 失败、qemu 未装）。D1 验收时解决。
- **T-2**：本机无 MySQL 服务器（只有 5.7 客户端）。M1 的 MySQL 集成测试需要一个 mysqld：
  尝试官方 macOS tarball（cdn.mysql.com）或装 qemu 后跑容器。
