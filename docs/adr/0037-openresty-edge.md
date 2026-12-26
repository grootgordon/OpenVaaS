# 0037 边缘数据面切换到 OpenResty

状态：Accepted
日期：2026-12-26

## 背景

原边缘节点是一个约 4500 行的单用途 Go 代理：自带磁盘缓存（每个对象一对 `.obj` / `.meta` 文件，索引用进程级互斥锁保护），响应体在用户态逐段复制，并发回源合并只在单个进程内生效，源站故障时不能返回过期副本。它能支撑单机演示，但不是 CDN 节点的实现方式。

控制面同时假设平台只有一个边缘节点：刷新任务带全局确认标记，第一个确认的节点让任务对其他节点消失，一次刷新实际只到达一个节点；按小时用量按（域名，小时）覆盖写入，多节点互相清零；每次域名轮询对每个域名执行三条查询。

## 决定

`openvaas-edge` 拆为两层。Go 二进制保留为管理进程：配置解析、控制面轮询（域名、任务、用量）、状态落盘、渲染 `nginx.conf`，并把 OpenResty 作为子进程启动和监督。OpenResty（nginx + LuaJIT）是数据面：nginx `proxy_cache` 承担缓存热路径（sendfile、共享内存索引、并发回源合并、原生条件与 Range 请求），Lua 只在 rewrite 阶段做每次请求一次的决策（按 Host 路由、URL 鉴权、TTL 规则、缓存键、Range 清洗）。

缓存分公共层与回源层：回源层是 Unix 套接字上的内部 server，按存储实例回源并写入携带每域名 TTL 的 `X-Accel-Expires`。刷新与预热改用缓存键中的代数（generation）：管理进程按域名和路径节点递增代数并推送，被刷新对象的下一个请求自然未命中，旧条目由 LRU 淘汰。播放列表经缓冲子请求改写后以修正的 `Content-Length` 返回。`cache.serve_stale` 开启时，源站故障返回过期副本。域名配置、刷新代数和缓存字节数经 admin Unix 套接字推送给数据面，数据面不读磁盘。控制面支持多节点：任务按节点投递与确认，用量按节点存储、按小时汇总，域名同步支持版本号 304。

原 Go 数据面保留一个发布周期，通过 `engine: embedded` 选择，作为生产回退路径；移除事项记录在 [TODO](../../TODO.md)。

## 影响

新增宿主依赖 OpenResty 1.21.4.1 及以上（已验证 1.31.9.1）。`make openresty` 从源码构建到 `./bin/openresty`，约 5 分钟，不在仓库外安装；找不到 OpenResty 时边缘启动失败并提示构建命令，集成测试跳过。部署步骤见[部署指南](../ops/DEPLOY.md)，日志位置与 `X-Cache` 含义见[运维手册](../ops/OPERATIONS.md)，架构见[架构设计](../design/ARCHITECTURE.md)。

有意的行为变化：源站故障时返回过期副本（`X-Cache: STALE`，新增取值，响应带 `Cache-Control: no-store`）；等待并发回源合并的请求报告 `HIT`（原为 `MISS`）；405 与 416 的响应体变为 nginx HTML 页，状态码与 `Content-Range` 不变；冷对象上的 `HEAD` 不填充缓存，后续 `GET` 才填充；`If-Modified-Since` 与 `If-Range` 由 nginx 原生支持；越出站点根目录的路径穿越在决策之前被 nginx 以 400 拒绝（原为 404），站点内的 `..` 归一化后与原实现一致；进程启动后、管理进程推送完状态之前，对象请求返回 503、`/healthz` 返回 503 与 `starting`，就绪探针据此等待；访问日志的 `time` 为 ISO 8601 格式，状态码、字节数和耗时为 JSON 数字。客户端地址只信任 `server.trusted_proxies` 中代理的 `X-Forwarded-For`。`cache.fill_timeout` 只由 `engine: embedded` 读取。升级前需先安装 OpenResty，旧缓存目录中的 `.obj` / `.meta` 文件不再使用，可手动删除。

性能（单机回环实测，见[边缘性能基线](../ops/EDGE-BENCHMARK.md)）：每请求 CPU 上 `openresty` 与 Go 数据面持平或更低——带签名的播放列表持平，普通小对象更低，大对象受回环带宽限制两者相同。改写后的播放列表始终带准确的 `Content-Length`：这是播放器兼容性（尤其是原生 HLS 实现）的要求，不用分块传输替代。为此播放列表经一次缓冲子请求取回；请求路径上的纯函数带快速路径、每个请求只做一次决策，使这项开销与不取回子请求的实现相当。
