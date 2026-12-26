# OpenVaaS 文档中心

从[快速开始](../README.zh-CN.md#快速开始)运行服务。开发联调优先使用[本机 MinIO 和 MySQL 二进制](ops/DEPLOY.md#本地联调)，部署参考[容器拓扑](ops/DEPLOY.md#3-容器拓扑)。

## 按问题查阅

| 要回答的问题 | 维护位置 |
|---|---|
| 用 Agent 接入服务？ | [Agent Guide](api/AGENT-GUIDE.md) · [llms.txt](../llms.txt) · [Python 上传示例](../examples/vod/upload.py) |
| 如何交付点播业务？ | [上线检查、业务验收与回退](ops/VOD-DELIVERY.md) |
| 产品承诺什么，如何验收？ | [需求与验收](requirements/README.md) |
| 当前系统如何实现？ | [架构与关键流程](design/ARCHITECTURE.md) · [边缘数据面](design/EDGE.md) |
| 当初为什么这样决定？ | [架构决策记录（ADR）](adr/README.md) |
| 如何调用接口？ | [MPS](api/API-MPS.md) · [VOD](api/API-VOD.md) · [多语言 SDK](api/SDK.md) · [动作索引](api/API-ACTIONS.md) |
| 如何运行和排障？ | [部署](ops/DEPLOY.md) · [控制台](ops/CONSOLE.md) · [运维](ops/OPERATIONS.md) · [存储兼容性](ops/S3-COMPAT.md) · [转码性能基线](ops/BENCHMARK.md) · [边缘性能基线](ops/EDGE-BENCHMARK.md) |
| 还有哪些工作？ | [TODO](../TODO.md) |

## 接口契约

公开动作以 Go 请求、响应类型和注册信息为准。修改源定义后运行 `make gen`，将生成物与代码一同提交。手写指南维护流程和示例。账号与管理员动作可在两个服务端点调用。SDK 使用独立版本 `2015-05-01`，服务端也接受目标服务版本。

| 服务 | 接口参考 | 机器可读契约 |
|---|---|---|
| MPS | [生成的参考](api/API-MPS-REFERENCE.md) | [OpenAPI](openapi/mps.openapi.json) · [快照](contract/mps.json) |
| VOD | [生成的参考](api/API-VOD-REFERENCE.md) | [OpenAPI](openapi/vod.openapi.json) · [快照](contract/vod.json) |
| 账号与密钥 | [用户](api/API-Identity-REFERENCE.md) · [管理员](api/API-Admin-REFERENCE.md) · [用法](api/SDK.md#管理访问密钥) | [用户 OpenAPI](openapi/identity.openapi.json) · [管理员 OpenAPI](openapi/admin.openapi.json) · [快照](contract/identity.json) |

## 维护规则

1. **一个主题一个维护位置。** 优先更新现有章节，其他页面用相对链接引用。项目文档放在 `docs/` 下，从本页或对应分类索引可达。仓库根目录保留中英文快速开始、Agent 指令、发现入口和待办。
2. **按影响同步修改。** 行为变化更新需求与验收，服务边界或数据流变化更新设计，重要取舍新增 ADR，配置变化更新部署或运维说明。只改受影响的内容。普通修复无需另写设计文档。
3. **区分现状与计划。** 当前设计描述已实现的行为。待办放在 TODO，完成后移除。旧方案和阶段验收材料归档，保留编号与验证范围。新决策通过替代关系追踪。
4. **随代码一起验证。** 运行 `make docs-check` 检查站内链接、目录归属、ADR 和生成物。评审时对照实现与测试确认行为描述，尤其是权限、默认配置和兼容性。性能基线由 `make bench` 单独更新。

## 历史资料

原项目中的 `G-xx`、`D-xx` 和章节号沿用以下资料的编号。历史结论仅适用于记录时的版本。

- [对标与差距清单](archive/GAP-ALIYUN.md) · [平台化原始方案](archive/DESIGN-PLATFORM.md)
- [MPS 独立交付目标](archive/GOAL-MPS.md) · [阶段验收证据](archive/GOAL-MPS-PROGRESS.md) · [早期决策 D-01 至 D-30](archive/DECISIONS.md)
