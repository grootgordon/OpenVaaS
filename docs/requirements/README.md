# 产品需求与验收

保留稳定的需求编号。调整现有需求时同步更新验收条件和测试。新增独立主题时使用简短文件名，在本页登记并链接相关设计。

| 编号 | 用户需要 | 可验证的验收条件 | 验证入口 |
|---|---|---|---|
| R-01 | 独立使用 MPS 处理媒体 | 无需启动 VOD 即可从已登记的桶提交任务、查询进度、取消任务并查看各路输出。 | [MPS 集成测试](../../internal/mps/mps_test.go) · [输出状态](../../internal/mps/timeout_test.go) |
| R-02 | 使用同一账号访问两个服务 | 普通用户仅用 AK/SK 签名。轮换密钥后可访问原资源，不能切换到其他账号。只读密钥不能写入。 | [密钥轮换](../../internal/vod/account_test.go) · [权限与委派](../../internal/mps/scope_test.go) |
| R-03 | 从 VOD 上传并播放视频 | 上传后可交给 MPS 转码，完成后取得播放地址，经边缘节点播放 HLS。 | [上传到播放](../../internal/e2e/e2e_test.go) |
| R-04 | 在故障与重试后得到一致的任务结果 | 重复提交同一幂等键不会创建多份任务。队列重复或丢失时仍能恢复处理。 | [并发幂等](../../internal/mps/notify_test.go) · [队列恢复](../../internal/mps/dispatch_test.go) |
| R-05 | 使用自己的对象存储 | 账号间同名桶相互隔离。自有桶登记要求允许的端点、已配置的主密钥和通过的读写探测。 | [存储测试](../../internal/mps/bucket_test.go) |
| R-06 | 通过控制台管理资源 | MPS 和 VOD 复用控制台。登录页和工作区默认使用简体中文，可切换至英文，浏览器允许本地存储时记住选择。普通用户只管理自己的资源，管理员可选择目标用户。停用密钥后原会话失效。 | [控制台会话](../../web/console/server_test.go) · [浏览器检查](../ops/CONSOLE.md#前端开发) |
| R-07 | 使用多语言 SDK 接入 | MPS、VOD、Identity 和 Admin 公开动作都生成 Go、Java、Python、TypeScript 客户端，四种语言均可上传文件并验证只读权限。已发布版本的兼容字段保持稳定。 | [SDK 验证](../api/SDK.md#重新生成与冒烟) · [冻结契约](../../internal/mps/frozen_test.go) |
| R-08 | 上传后可以恢复处理 | 票据仅完成一次，刷新使旧令牌失效。已确认分片可按大小和摘要续传，迟到的写入不能覆盖新内容。自动处理响应丢失后复用原任务 ID。对账恢复探测和转码结果，终态回调重复时只结算一次。 | [续传](../../internal/vod/parts_test.go) · [票据与并发结算](../../internal/vod/delivery_test.go) · [故障恢复](../../internal/vod/ingest_test.go) |
| R-09 | 业务方能排查失败与重试 | 拉取任务能恢复失效认领。按账号查看失败回调并重新投递，保留事件 ID。日志和历史列表不暴露原始凭证。 | [拉取与投递](../../internal/vod/operations_test.go) · [交付清单](../ops/VOD-DELIVERY.md) |
| R-10 | 开发者和 Agent 能发现真实接口 | 在线动作目录与公开契约一致，签名根路径和动作路径共享认证、授权与防重放校验。 | [在线契约](../../internal/vod/discovery_test.go) · [Agent Guide](../api/AGENT-GUIDE.md) |
| R-11 | 多个边缘节点共同提供播放 | 每个节点独立执行刷新与预热并确认，刷新到达全部节点；用量按节点记录、查询时汇总；一个节点不可用不影响其他节点。 | [节点投递与用量](../../internal/vod/edge_sync_test.go) · [边缘数据面](../../internal/edge/openresty_test.go) |
| R-12 | 边缘播放在大流量下保持正确 | 带签名的播放列表与分片可缓存、可分段请求，改写后的播放列表仍带准确长度；源站故障时返回过期副本而非错误；未开启限流时请求不被拒绝；访问日志不记录查询串。 | [边缘集成测试](../../internal/edge/openresty_test.go) · [边缘设计](../design/EDGE.md) · [限流与日志](../../internal/edge/headers_log_openresty_test.go) |

实现见[架构设计](../design/ARCHITECTURE.md)。[接入示例](../api/SDK.md)列出各服务当前覆盖范围。
