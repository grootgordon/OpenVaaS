# 设计决策记录（DECISIONS）

> 目标与规则见 [GOAL-MPS.md](GOAL-MPS.md) 第 5 节：待定项按 DESIGN-PLATFORM.md 的"建议"列实施并做成配置，
> 每个假设记一条；真正需要用户的汇总到文末"待用户确认"。
> 条目编号 D-xx，按时间追加，不改写历史条目。

## D-01 compose 的 MySQL/Redis 先就位、后接线（M0）

DESIGN-PLATFORM.md 7.8/14 把 Redis 集群细节列为待定，但单机 Redis 无待定项。M0 的 compose
把 mysql:5.7 与 redis:7 作为基础设施服务加进来（healthcheck、数据卷、密码经环境变量注入），
应用侧消费它们的代码（数据库驱动、Redis 队列分发）随 M1 落地。选 5.7 是因为待定项 3 的建议
（迁移脚本按 5.7 兼容写法），排序规则 utf8mb4_bin 保持与 SQLite 的区分大小写语义一致。

## D-02 S3 环境变量统一为 `OPENVAAS_S3_*`（M0）

compose 与 deploy/config 原来用 `S3_ENDPOINT` 等名字，与 `OPENVAAS_` 前缀约定不一致。统一改名
（`OPENVAAS_S3_ENDPOINT` 等），不做旧名兼容——仓库内无外部消费者。

## D-03 真实 MinIO 测试模式用 `-p 1` 顺序跑包（M0）

多个测试包共用固定桶名（mps-1001、ovod-1001），文件系统模式下各包有独立临时根目录，
真实共享服务器则没有。`scripts/test-minio.sh` 用 `go test -p 1` 顺序执行包，恢复与 fs 模式
相同的隔离级别；每次运行用全新 MinIO 数据目录，避免跨运行的精确计数断言被污染。

## D-04 compose 默认内置 MinIO 作为对象存储（M0）

正式形态不再要求自备 S3 端点：默认指向 compose 内的 MinIO（quay.io 镜像，Docker Hub 已下架），
需要外部存储时改 `OPENVAAS_S3_*` 即可。与"业务方自带桶登记"不冲突——那是业务方登记自己的桶，
平台演示/一体化数据用平台自己的 MinIO。

## 待用户确认

（暂无；下面每条"待确认"汇总到这里时会把 D-xx 一并引用。）
