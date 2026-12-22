# 产品需求与验收

保留稳定的需求编号。调整现有需求时同步更新验收条件和测试。新增独立主题时使用简短文件名，在本页登记并链接相关设计。

| 编号 | 用户需要 | 可验证的验收条件 | 验证入口 |
|---|---|---|---|
| R-01 | 独立使用 MPS 处理媒体 | 无需启动 VOD 即可从已登记的桶提交任务、查询进度、取消任务并查看各路输出。 | [MPS 集成测试](../../internal/mps/mps_test.go) · [输出状态](../../internal/mps/timeout_test.go) |
| R-02 | 使用同一账号访问两个服务 | 普通用户仅用 AK/SK 签名。轮换密钥后可访问原资源，不能切换到其他账号。只读密钥不能写入。 | [密钥轮换](../../internal/vod/account_test.go) · [权限与委派](../../internal/mps/scope_test.go) |
| R-03 | 从 VOD 上传并播放视频 | 上传后可交给 MPS 转码，完成后取得播放地址，经边缘节点播放 HLS。 | [上传到播放](../../internal/e2e/e2e_test.go) |
| R-04 | 在故障与重试后得到一致的任务结果 | 重复提交同一幂等键不会创建多份任务。队列重复或丢失时仍能恢复处理。 | [并发幂等](../../internal/mps/notify_test.go) · [队列恢复](../../internal/mps/dispatch_test.go) |
| R-05 | 使用自己的对象存储 | 账号间同名桶相互隔离。自有桶登记要求允许的端点、已配置的主密钥和通过的读写探测。 | [存储测试](../../internal/mps/bucket_test.go) |
| R-06 | 通过控制台管理资源 | 普通用户只管理自己的资源。管理员可选用户或查看全局任务。停用密钥后原会话失效。 | [控制台会话](../../web/console/server_test.go) · [浏览器检查](../ops/CONSOLE.md#前端开发) |
| R-07 | 使用多语言 SDK 接入 | 已类型化的 MPS、VOD 公开动作可生成 Go、Java、Python、TypeScript 客户端。已发布版本的兼容字段保持稳定。 | [SDK 验证](../api/SDK.md#重新生成与冒烟) · [冻结契约](../../internal/mps/frozen_test.go) |

实现见[架构设计](../design/ARCHITECTURE.md)。[接入示例](../api/SDK.md)列出各服务当前覆盖范围。
