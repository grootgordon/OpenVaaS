# 架构决策记录

影响服务边界、公开契约、数据归属或部署方式，且后续变更需要协调多个模块时，记录一项 ADR。日常修复和可局部撤销的实现细节随代码评审。

[早期决策 D-01 至 D-30](../archive/DECISIONS.md)保留原编号。后续按序使用四位编号，每项一份 `NNNN-short-name.md`，并在此登记。编号永久保留。下列首批记录追溯已有实现，日期为记录日期。

- [0031 · MPS 与 VOD 的服务边界](0031-mps-vod-boundary.md)
- [0032 · 签名密钥与账号归属](0032-account-scope.md)
- [0033 · 本地二进制与容器部署](0033-development-deployment.md)
- [0034 · 点播上传与异步处理一致性](0034-vod-ingest.md)
- [0035 · 可发现的公开接口与兼容路由](0035-api-discovery.md)
- [0036 · 保留已分配的账号 ID](0036-account-lifetime.md)
- [0037 · 边缘数据面切换到 OpenResty](0037-openresty-edge.md)

## 新建与替代

新提案使用 `Proposed`。采纳后改为 `Accepted`，未采纳改为 `Rejected` 并保留理由。改动已采纳的决定时新建 ADR，在新旧记录间互链。新决定生效后将旧记录标为 `Superseded`，保留原文。同步更新受影响的需求和设计。

```markdown
# NNNN 简短标题

状态：Proposed
日期：YYYY-MM-DD

## 背景
说明问题、约束与可选方案。

## 决定
写清选择、原因和适用范围。

## 影响
说明代价、兼容性与验证方式，链接相关需求、设计或被替代的 ADR。
```
