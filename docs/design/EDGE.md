# OpenVaaS 边缘数据面设计

本文说明 `openvaas-edge` 数据面的实现：进程组成、请求处理流程、缓存、刷新与预热、回源、播放列表改写、状态推送、日志与指标、限流，以及修改数据面前必须遵守的 nginx 规则。边缘节点在总体架构中的位置见[架构设计](ARCHITECTURE.md)第 4.4 节，决策背景见 [ADR 0037](../adr/0037-openresty-edge.md)，配置项见[部署说明](../ops/DEPLOY.md#46-点播服务)，日志位置与排障见[运维手册](../ops/OPERATIONS.md)。代码位于 `internal/edge`（Go 管理进程）与 `internal/edge/openresty`（nginx 模板与 Lua 模块），本文所有名称以代码为准。

---

## 1. 进程与运行目录

边缘节点是一个 Go 管理进程和一个 OpenResty（nginx + LuaJIT）子进程：

- **管理进程**（`internal/edge/manager.go`）：解析配置、查找并校验 OpenResty 可执行文件、渲染 `nginx.conf` 与 `stores.lua`、提取内嵌 Lua 资产、把 OpenResty 作为子进程启动和监督，并运行三个控制面循环（域名同步、用量上报、缓存字节数测量）。
- **数据面**（nginx）：一个公共层 server 承担请求热路径，一个回源层 server 按存储实例回源，一个 admin server 只服务管理进程。三者共享同一份缓存与 Lua 状态。

监听与套接字：

| 监听 | 说明 |
|---|---|
| `server.listen`（默认 `:8082`） | 公共入口，面向客户端 |
| `server.tls_listen`（可选） | TLS 入口，location 与公共层完全相同 |
| `run/admin.sock`（unix，0600） | 管理进程 → 数据面的状态与管理接口 |
| `run/origin.sock`（unix，0600） | 公共层 → 回源层的内部转发，上游 `upstream origin_tier` 带 keepalive 32 |

运行目录是缓存目录同级的 `run`（权限 0700，每次启动重新收紧）。文件与权限：

| 文件 | 权限 | 内容 |
|---|---|---|
| `nginx.conf` | 0600 | 渲染出的 nginx 配置，不含存储凭证 |
| `stores.lua` | 0600 | 回源层读取的存储表，S3 凭证只在这里 |
| `admin.sock` / `origin.sock` | 0600 | 两个 unix 套接字，nginx 绑定后由管理进程 chmod |
| `domains.json` | 0600 | 最后一次同步的域名配置（含明文 URL 鉴权密钥） |
| `state.json` | 0600 | 任务游标 `last_task_id` 与刷新代数 |
| `usage.json` | 0600 | 待上报的按小时用量计数（保留 48 小时） |
| `error.log` | — | nginx 错误日志（error 级别） |
| `nginx.pid`、`logs/`、`*_temp/` | — | pid 文件、nginx 启动早期日志目录与临时目录，全部在运行目录内 |
| `lua/<内容哈希>/` | 0644 | 从二进制提取的 Lua 模块；哈希目录按版本隔离，升级不混用 |

管理进程以 `openresty -p <run> -c nginx.conf -g "daemon off;"` 启动子进程，独立进程组（`Setpgid`），Linux 上设 `Pdeathsig`，管理进程崩溃时内核终止子进程。就绪判定是 admin 套接字上的 `GET /state` 应答（期限 30 秒），提前退出则以 `error.log` 末尾报错。意外退出按 1s、2s、4s……（上限 30s）退避重启，连续十次失败才结束 `Run`；每次重启成功后重推全部状态并触发一次缓存目录测量。停止顺序：`POST /flush` → 等待 1.5 秒 → 取走最终用量 → 停循环 → `SIGTERM`（`worker_shutdown_timeout 15s`，20 秒后 `SIGKILL` 进程组）→ 上报并落盘用量。

---

## 2. 请求处理流程

每个对象请求经过两层数据面：

```
客户端
  │
  ▼
公共层 server（server.listen）
  │ rewrite     decide.lua：方法、就绪、域名、Referer、CORS、
  │             路径、URL 鉴权、TTL、缓存键、Range、旁路与大小判定
  │ preaccess   limit_req / limit_conn（429 → @rate_limited）
  │ access      decide.probe_step：未知键的 HEAD 探测（在限流之后）
  │ content     proxy_cache 命中即返回；未命中经 origin.sock 转发回源层
  │ header      headers.lua：上游头放行名单、ETag、X-Cache、Cache-Control
  │ log         log.lua：用量与指标计数、日志行变量
  ▼
回源层 server（origin.sock）── fs try_files / S3 签名 / 自定义源站
```

决策在缓存 location（`/` 与 `/__fetch/`）的 rewrite 阶段执行（`decide.lua` 的 `run`），步骤如下：

| 步骤 | 内容 | 失败应答 |
|---|---|---|
| 方法 | 只接受 GET、HEAD、OPTIONS | 405，`Allow: GET, HEAD, OPTIONS`，正文为 nginx 默认错误页 |
| 就绪 | worker 尚未加载过推送的状态 | 503 `edge is starting` |
| 域名 | 按 `ngx.var.host` 查编译后的域名表；状态须为 Enabled | 未知名 404 `domain not found`；停用 403 `domain disabled` |
| Referer | 白/黑名单匹配（`referer.lua`） | 403 `referer not allowed` |
| CORS | 域名开启 `Cors` 时先写三个 `Access-Control-*` 响应头；OPTIONS 返回 204（带 `Allow` 与预检头），不接触源站 | — |
| 路径 | `raw` = 百分号解码后的请求路径（解码，不规范化）；`key_path` = `path.Clean("/" .. raw)` 去掉首斜杠 | — |
| URL 鉴权 | 域名开启时校验 `auth_key`（A/B/C 型，`urlauth.lua`）；`auth_path` 非空时按 `auth_path` 验签，并要求请求路径等于它或位于其目录之下 | 403 `url auth failed` |
| TTL | 域名 `CacheExpired` 规则按序匹配（suffix 比后缀、path 前缀匹配、all 恒真，首个命中生效），否则 `cache.default_ttl` | — |
| 缓存键 | 作用域 + 代数链 + `key_path` + 规范化查询串（见第 3 节） | — |
| Range | 恰好一个合法的 `bytes=` 范围被采用：旁路时转发源站，缓存时源站取回完整对象、由 nginx 切分；非法或多段范围从请求中删除，按完整对象应答 | — |
| TTL 为 0 | 旁路：置 `$ov_bypass`，`proxy_cache_bypass` 与 `proxy_no_cache` 生效，直接回源且不缓存 | — |
| 大小判定 | `ov_sizes` 共享表查已知尺寸；未知的对象请求在 access 阶段经 `/__head/` 发一次 HEAD 探测并记录尺寸（TTL 1 小时）；超过 `cache.max_object_bytes` 旁路并携带客户端 Range | — |

Lua 产生的拒绝统一是纯文本正文（`Content-Type: text/plain; charset=utf-8`），如 `url auth failed`；主请求经 `ngx.exec` 跳到命名 location 输出，子请求只带状态码。上游侧：源站 404 透传为 404 `object not found`，416 原样透传（nginx 原生正文），其余任何上游状态（含重定向）被回源层转为 502 `origin fetch failed`。所有拒绝都带 `Via: openvaas-edge` 与 `X-Request-Id`。

响应头过滤（`headers.lua`）：`final_headers` 从上游响应头、决策上下文和缓存状态算出完整的最终响应头集合。缓存 location 的过滤先删掉不放行的上游响应头（决策阶段设置的 CORS 头也在这里被删，随后从域名记录重新写入），再应用这个集合；上游保留的 `Content-Length`、`Last-Modified`、`Content-Range`、`Date` 原样保留，不重复写入，以保持 nginx 的标准头名写法。播放列表的父请求对子请求的原始响应头运行同一个函数。

决策里的纯函数（`path.lua`、`playlist.lua`、`urlauth.lua`、`referer.lua`）对常见输入走快速路径（无需解码的路径和参数、本来就干净的路径、不含保留字符的查询串），其余输入仍走完整的逐字符实现；行为由冻结的旧实现和随机差分测试保证不变（见第 11 节）。每个请求只做一次决策、查询串只规范化一次，这些决定了边缘的每请求 CPU（见[边缘性能基线](../ops/EDGE-BENCHMARK.md)）。

播放列表请求进入 `location ~* \.m3u8$` 的独立决策（`decide.playlist`）：未开启 URL 鉴权的域名直接 `ngx.exec` 进缓存 location；开启的域名落入缓冲子请求改写（见第 6 节）。预热请求走 `/__warm/`（`decide.warm`），跳过全部客户端检查。

---

## 3. 缓存

缓存分两层。公共层持有磁盘缓存：`proxy_cache_path <cache.dir> levels=1:2 keys_zone=openvaas:<keys_zone> max_size=<max_bytes> inactive=<inactive> use_temp_path=off min_free=100m`；回源层把域名规则算出的 TTL 写进应答头 `X-Accel-Expires`，成为该条目的实际有效期。`proxy_cache_valid 200 206 304 30d` 只是不带 TTL 头时的上限。

缓存键（`path.lua` 的 `cache_key`）由四段组成：

| 组成 | 取值 |
|---|---|
| 作用域 | `域名 \0 租户 ID \0 store \0 bucket \0 origin_type \0 origin_address`（`state.lua` 编译域名时生成）；域名迁移账号或源站后旧条目自然失联 |
| 代数链 | 该路径从根到对象的刷新代数：`g("")|g("/a")|g("/a/b")|…`，无记录的节点取 0（`state.generation_chain`） |
| 路径 | 清洗后的 `key_path` |
| 查询串 | 规范化查询串：键排序、值保持请求顺序、移除 `auth_key` 与 `auth_path`、无法解析时保留原始键值对；域名 `IgnoreQueryString` 时为空 |

其余规则：

- **并发回源合并**：`proxy_cache_lock on`（timeout 30s，age 30s）。同一键未命中时只有一个请求回源，等待方最后报告 `HIT`。
- **条件回源**：`proxy_cache_revalidate on`。条目过期后 nginx 携带缓存中的验证器回源，304 使旧内容继续使用并刷新 TTL（`REVALIDATED`）。客户端自己的 `If-None-Match`、`If-Modified-Since`、`If-Range` 不转发源站（`proxy_set_header` 置空），条件请求由 nginx 对缓存条目原生应答。
- **过期副本**：`cache.serve_stale`（默认开）渲染 `proxy_cache_use_stale error timeout http_500 http_502 http_503 http_504`。源站故障时返回过期副本，`X-Cache: STALE`，响应带 `Cache-Control: no-store`；未缓存过的对象仍返回 502。
- **大小上限**：nginx 没有缓存对象大小上限，超限判定由数据面自己完成——`ov_sizes` 共享字典（32m）记录缓存键到对象尺寸（HEAD 探测的 200 应答与每次完整 200 响应都会写入，1 小时过期），尺寸未知或超过 `cache.max_object_bytes` 的对象旁路直读源站，不写入缓存。主请求的探测延迟到 access 阶段（`decide.probe_step`），在限流之后执行，被限流拒绝的请求不产生回源。
- **Range**：缓存保存完整对象，Range 请求由 nginx 从缓存原生切分（206、`Content-Range`、越界 416）。旁路对象的范围原样转发源站。
- **淘汰**：`max_bytes` 与 `inactive` 的 nginx LRU；被刷新对象因缓存键改变而不再命中，旧条目由 LRU 淘汰。

`X-Cache` 取值（`headers.lua` 取 `$upstream_cache_status`，为空时置 `BYPASS`）：

| 取值 | 含义 |
|---|---|
| `HIT` | 命中缓存；在 `proxy_cache_lock` 下等待其他请求回源填充的请求也算 |
| `MISS` | 未命中，回源读取并写入缓存 |
| `EXPIRED` | 条目过期，回源取回了新内容 |
| `REVALIDATED` | 条目过期，源站以 304 确认未变化，继续用旧内容并刷新 TTL |
| `BYPASS` | 按规则不缓存（TTL 为 0、超过大小上限），直接回源 |
| `STALE` | 源站故障时返回的过期副本（响应带 `Cache-Control: no-store`） |

---

## 4. 刷新与预热

刷新和预热不扫描缓存目录。管理进程维护每个域名、每个路径节点的刷新代数（`internal/edge/generations.go`）：路径规范化为前导斜杠加 `path.Clean`，空路径代表整域。`Refresh` 任务与带路径的 `Dir` 任务递增对应节点的代数；不带路径的 `Dir` 递增域名级代数。缓存键包含从根到对象的代数链，被刷新对象的下一个请求自然未命中并回源，旧条目交给 LRU。

代数在 `state.json` 中持久化。每个任务页的执行顺序是：执行任务 → 写 `state.json` → 经 admin 套接字推送代数 → 确认（ack）→ 推进游标。推送失败会中止本页且不确认，游标不动，任务在下次同步重新执行；任务本身幂等，重复执行安全。推送失败同时置脏标记，之后的每次同步都会重试推送——即使控制面已对该配置返回 304。

预热经 admin 套接字发起（`POST /preload`），管理进程对任务的每个目标域名调用一次。数据面以 `/__warm/<域名><对象路径>` 子请求填充同一份缓存（`decide.warm`）：跳过方法、就绪、域名、Referer、URL 鉴权等客户端检查，但沿用域名的 TTL 规则——TTL 为 0 的对象不预热。预热结果（状态码与 `X-Cache`）返回给管理进程，状态码 300 以上记日志跳过。

---

## 5. 回源层

回源层是 `origin.sock` 上的内部 server，一个 location 对应一个存储实例，外加自定义源站。公共层转发时只携带 `X-OpenVaaS-TTL`、`X-OpenVaaS-Bucket`、`X-OpenVaaS-Origin-Host`、`X-OpenVaaS-Origin-SNI`、`Range` 与重验证用的条件头；`proxy_pass_request_headers off`，客户端的其他请求头一律不转发。`User-Agent` 固定为 `openvaas-edge`。TLS 上游用 `proxy_ssl_verify on` 校验证书（CA 包来自 `server.ca_file` 或常见系统位置；配置了 https 存储却找不到 CA 包时启动失败）。

| 源站 | 实现 |
|---|---|
| fs 存储 | 正则 location 捕获桶名（`ValidateBucket` 规则）与对象键，`root <存储根>` + `try_files /$bucket/$key =404`，即 `pkg/storage/fs.go` 的 `<root>/<bucket>/<key>` 布局 |
| S3 存储 | `s3origin.lua` 在回源层现场签名（ SigV4 头签名：`Authorization`、`x-amz-date`、`x-amz-content-sha256: UNSIGNED-PAYLOAD`，签名头固定为 `host;x-amz-content-sha256;x-amz-date`），凭证来自 `stores.lua`；路径风格默认（`/<bucket>/<key>`），virtual-host 风格用 `Host: <bucket>.<endpoint>`；`Range` 与 `If-None-Match` 转发 |
| 自定义源站（OriginType `self`） | 完整上游 URI 由公共层构造并双重百分号编码后放入路径（nginx 进站解码一次，回源层再解码一次，字节精确往返）；`Host` 与 `proxy_ssl_name` 保持源站主机名 |

自定义源站的私网防护（`origin.lua`）：`allow_private_origins` 关闭时，主机名经配置的 DNS 解析（`server.resolver`，默认 `/etc/resolv.conf`），解析出的全部 A/AAAA 地址必须公网，连接固定使用校验过的第一个地址——解析之后的 DNS 变更无法把连接引向他处。字面 IP 直接判定。拒绝或解析失败返回 502 `origin fetch failed`。地址解析失败在域名编译时就固定为坏源站，该域名的每个请求都返回同一错误。域名的 bucket 或 key 为空、store 未知同样在转发前失败。

上游应答头的处理：`X-Accel-Redirect`、`X-Accel-Buffering`、`X-Accel-Limit-Rate`、`X-Accel-Charset` 用 `proxy_ignore_headers` 关闭处理并 `proxy_hide_header` 隐藏（租户源站不得内部重定向边缘），`X-Accel-Expires` 隐藏；重定向与 404、416 之外的一切状态经 `error_page` 转为 502。超时：连接 5s，发送与读取各 60s。

---

## 6. 播放列表改写

开启 URL 鉴权的域名的 `.m3u8` 请求走缓冲子请求（`decide.playlist_content`），原因：`body_filter` 在缓存命中时改不了 `Content-Length`，直接在输出过滤阶段改写会截断正文。子请求取回的是缓存中的源站字节：

1. 决策阶段保存客户端的 `If-None-Match`，并清掉请求的 `Range`、`If-None-Match`、`If-Modified-Since`、`If-Range`——capture 必须看到完整对象，否则子请求可能返回 304 或分片。
2. content 阶段把本次的决策放进模块级交接槽，再 `ngx.location.capture` 请求 `/__fetch/<路径>`（缓存 location，命中直接返回，未命中照常回源并写缓存）。子请求的 rewrite 阶段（`decide.run`）发现交接槽里有决策，直接据此写入路由变量，不跑第二次决策，也不应用响应头过滤，只把自己的缓存状态回填到交接槽。capture 同步执行：子请求的 rewrite 阶段在 capture 返回之前、在本 worker 处理任何其他请求之前运行，父请求在 capture 返回后（出错时同样）清空交接槽，所以决策不会串到别的请求。经 `ngx.exec` 进入 `/__fetch/` 的未签名播放列表没有交接槽，照常走完整决策。
3. 父请求用 `headers.final_headers` 从子请求的原始响应头一次性算出最终响应头（CORS、自定义响应头、ETag 规范化、Content-Type 回退、Cache-Control 与固定头），由 `headers.apply` 写入；子请求的 `Content-Length` 与 `Transfer-Encoding` 不转发；`X-Cache` 与用量计入随子请求的缓存状态。
4. 子请求为 200 时：客户端 `If-None-Match` 与取回的 ETag 弱比较（含列表与 `*`），命中则回 304 无正文；否则 `playlist.lua` 改写正文——相对 URI（分片、变体及 `#EXT-X-KEY`、`#EXT-X-MAP`、`#EXT-X-MEDIA`、`#EXT-X-I-FRAME-STREAM-INF` 的 `URI="..."` 属性）追加 `auth_key` 与百分号编码的 `auth_path`，已有查询串保留、陈旧的鉴权参数替换、绝对 URI 不动、CRLF 与空行保留——并以 `ngx.header["Content-Length"] = #out` 发送修正后的长度。
5. HEAD 请求发送改写后的长度，不发送正文。

缓存里始终是源站字节，每次应答基于请求自己的鉴权参数现算现发。未开启 URL 鉴权的域名不经过这条路径，播放列表是普通缓存对象。

---

## 7. 状态推送与管理接口

数据面不读磁盘。域名配置、刷新代数、缓存字节数、预热请求与用量取走都经 admin 套接字（JSON，`internal/edge/admin.go` ↔ `admin.lua`）：

| 方法与路径 | 作用 |
|---|---|
| `GET /state` | `StateVersion`、域名数、OpenResty 版本、启动时间；管理进程以此判定就绪 |
| `PUT /state/domains` | 存入域名配置 JSON（VOD 下发的原样格式），递增状态版本 |
| `PUT /state/generations` | 存入刷新代数，递增状态版本；`?task=` 提示计入 `openvaas_edge_tasks_total` |
| `POST /preload` | 经 `/__warm/` 子请求预热一个对象，返回状态码与 `X-Cache` |
| `GET /usage` | 最近 48 小时的累计计数：请求数、流量字节、命中字节，按（租户、域名、小时）一行 |
| `GET /stats` | 缓存字节数、域名数、累计请求数 |
| `PUT /stats/cache_bytes` | 管理进程推送的缓存目录大小（数据面没有文件系统 API） |
| `POST /flush` | 各 worker 在 100 毫秒内把本地计数刷入共享内存 |

推送时机：子进程就绪后立即推送域名与代数（重启后的数据面从零开始，无条件全量推）；之后域名配置变化即推、任务页确认前推代数、每个 `cache.size_interval`（默认 60 秒）推一次缓存字节数。推送未确认的状态带脏标记，后续每轮同步重试（见第 4 节）。

Lua 侧的状态镜像是 `ov_state` 共享字典（4m）：`version`、`domains`、`generations` 三个键。每个 worker 保留一份编译后的本地副本，`state.refresh` 在每次请求时检查版本号，版本变化才重新解码编译；解码失败保留旧表并按版本只记一次错误日志（内容含签名密钥，不入日志）。版本号 0 表示尚未推送：此时对象请求返回 503，`/healthz` 返回 503 与 `status: "starting"`，就绪探针据此等待。

用量计数三级汇聚：worker 在本地表累加（log 阶段，子请求不计），每秒定时刷入 `ov_usage` 共享字典；管理进程每个 `control_plane.usage_interval`（默认 60 秒）调 `GET /usage` 取累计值，减去上次轮询的基线得到增量累入 `usageTracker`；计数倒退意味着 OpenResty 在管理进程未察觉时重启过，此时只重建基线、不累计。上报记录带 `node_id`，成功后标记、落盘 `usage.json`，48 小时外的桶删除。

---

## 8. 访问日志与指标

访问日志是 JSON 行（`log_format openvaas_json escape=json`，`buffer=64k flush=1s`），写 `log.access_log` 指定的文件，为空时写 `/dev/stdout`（管理进程把子进程标准输出原样透传）。字段：

| 字段 | 取值 |
|---|---|
| `time` | `$time_iso8601` |
| `request_id` / `method` | `$request_id`、请求方法 |
| `domain` | 决策命中的域名；未知域名回退 Host |
| `path` | 解码后的请求路径 |
| `query` | 恒为空字符串——查询串可能携带签名，永不记录 |
| `status` / `bytes` | `$status`、`$body_bytes_sent`（JSON 数字） |
| `cache` | `X-Cache` 取值 |
| `duration_ms` | `$request_time` × 1000，毫秒三位小数（JSON 数字） |
| `client_ip` | 受信代理规则后的客户端地址 |
| `user_agent` / `range` | 原样 |
| `referer` | 只保留 http/https 的 scheme、host、path；去掉用户信息与查询串 |

客户端地址规则：`server.trusted_proxies` 中的 CIDR 才被允许改写地址（`set_real_ip_from` + `real_ip_header X-Forwarded-For` + `real_ip_recursive on`），限流与访问日志看到同一个结果。Edge 位于入口代理之后时，代理必须在名单中，否则全部访客按代理地址计数。

`/metrics`（Prometheus 文本）暴露的指标：

| 指标 | 标签 | 说明 |
|---|---|---|
| `openvaas_edge_requests_total` | `domain`, `status` | 请求数 |
| `openvaas_edge_bytes_total` | `domain` | 发出的正文字节 |
| `openvaas_edge_cache_lookups_total` | `result` | `X-Cache` 取值的小写 |
| `openvaas_edge_tasks_total` | `type` | 执行的维护任务（推送代数时的 `?task=` 提示） |
| `openvaas_edge_rejections_total` | `reason`（`rate` / `conn`） | 被限流拒绝的请求数 |
| `openvaas_edge_cache_bytes` | — | 管理进程推送的缓存目录字节数（gauge） |
| `openvaas_edge_upstream_seconds` | — | 回源耗时直方图（桶 0.005s 至 30s，另含 `_sum` 与 `_count`） |

`/healthz` 返回 `status`（`ok` 或 `starting`）、`service`、`domains`、`cache_bytes`。两个端点绕过域名路由，也不受限流约束。

---

## 9. 限流

`server.limits` 默认关闭。开启后（`limits_openresty_test.go` 覆盖三种组合）：

- **请求速率**：`limits.requests_per_second` 与 `limits.burst` 必须同时设置，渲染为 `limit_req_zone $binary_remote_addr zone=ov_req:10m rate=…` + `limit_req … burst=… nodelay`。nginx 只接受整数速率或每分钟速率：整数速率渲染为 `r/s`，小数速率向下取整渲染为 `r/m`（每分钟不足一次取 1r/m），保护不会比配置更松。
- **并发连接**：`limits.connections_per_ip` 渲染为 `limit_conn_zone $binary_remote_addr zone=ov_conn:10m`。
- **作用位置**：两条限制只挂在对象 location（`/` 与 `.m3u8`）上；`/healthz` 与 `/metrics` 不受限，监控在被限流的边缘上仍然可用。
- **按键**：`$binary_remote_addr` 是 real_ip（post-read 阶段）改写后的客户端地址，与访问日志一致；入口代理不在 `server.trusted_proxies` 中时，所有访客都按代理地址计数，等同于对整个入口限流。
- **拒绝**：`limit_req_status` / `limit_conn_status` 均为 429，`error_page 429 = @rate_limited`，正文 `request limit exceeded`，带 `Via` 与 `X-Request-Id`；计数进入 `openvaas_edge_rejections_total`。
- **探测顺序**：未知对象的大小探测在 access 阶段、限流之后执行，被拒绝的请求不产生回源（`TestLimitsBoundOriginProbes`）。

---

## 10. nginx 配置规则与已知陷阱

以下规则全部来自实测，改模板或 Lua 前先读这一节：

| 规则 | 原因 |
|---|---|
| 决策放在 `rewrite_by_lua`，不用 `access_by_lua` | nginx 对子请求跳过 access 阶段：`ngx.location.capture` 发起的子请求不执行 `access_by_lua`，缓存 location 的决策必须发生在 rewrite 阶段 |
| 内部 location 必须用 `^~` 前缀匹配（`/__fetch/`、`/__head/`、`/__warm/`） | 普通前缀 location 会被正则 location 截获：`.m3u8` 的正则 location 若先匹配 `__fetch` 子请求，播放列表改写会递归 |
| 播放列表改写用缓冲子请求，不用 `body_filter` | `body_filter` 在缓存命中时改不了 `Content-Length`，正文按旧长度截断 |
| 超大对象旁路靠 `ov_sizes` 尺寸表加 HEAD 探测 | nginx 没有缓存对象大小上限，`proxy_max_temp_file_size` 不阻止对象进入缓存 |
| 非法或多段 `Range` 在 Lua 中删除该头 | nginx 对这类头自己回 416 或分段响应，删除后才能保持"忽略该头、返回完整对象"的语义 |
| `header_filter_by_lua` 只在缓存 location 内声明，不放 server 级 | server 级 filter 也会在 capture 的父请求上运行，播放列表 location 已复制子请求头，第二次运行会覆盖 `X-Cache` |
| 响应头过滤先删不放行的上游头，再写自己的头 | nginx 把部分响应头保存在独立字段里（`Cache-Control` 是一个）：只写不删时上游那条不会被替换，应答里出现两条 |
| `Accept-Ranges` 由回源层统一给出，Lua 只在上游没带时才写 | nginx 的范围过滤靠内部指针找到这个头：用 `proxy_hide_header` 或在 Lua 里删除都会让 Range 请求退回 200；上游带了再从 Lua 写一条则应答里出现两条。回源层对自定义源站和 S3 源站隐藏源站自己的那行并补一条标准的，Lua 用 `$upstream_http_accept_ranges` 判断上游是否已带 |
| `add_header X-Accel-Expires` 不带 `always` | 带 `always` 会给被拦截的 404 也打上 TTL，nginx 随即缓存该 404、后续请求不再回源；只打在 200/206/304（`add_header` 默认状态码）上 |
| capture 需要继承状态时显式声明：变量用 `copy_all_vars = true`，`geo` 而非 `set`，`error_page` 后自行恢复 `ngx.ctx` | `ngx.location.capture` 的子请求默认拿到全新的变量数组和 `ngx.ctx`；`set` 声明的变量在子请求的 rewrite 阶段被重置而 Lua 写入的 `geo` 变量保留；capture 的 `vars` 选项不能赋值 `geo` 变量（nginx 拒绝 "failed to adjust the subrequest"），预热目标因此放在 capture URI 本身 |
| rewrite 阶段结束请求必须 `ngx.exit`，不能只设 `ngx.status` | 只设状态码时 rewrite 阶段照常走完，nginx 继续执行 `proxy_pass`：被拒绝的方法曾被原样转发到租户源站 |
| 查询参数恰好解码一次 | nginx `$arg_*` 变量不做百分号解码，而 Go 侧语义是解码后的值；`auth_path=%2F…` 这类参数需要一次 `unescape` |
| `duration_ms` 由 `$request_time` 乘 1000 后格式化 | `$request_time` 基于事件循环的毫秒时钟，同一次事件循环内完成的请求读数为 0；直接按秒写日志把快请求都记成 `0.000` |
| 就绪前对象请求回 503、`/healthz` 回 503 `starting` | 启动后监听先就绪、状态推送在后；此刻不能把"未推送"答成 404，就绪探针依赖 503 区分 |
| 上游 `X-Accel-Redirect` 要 `proxy_ignore_headers` | 仅 `proxy_hide_header` 只是藏头不阻止处理，proxy 模块仍会跟随重定向；必须在回源层关闭这几个头的处理 |
| 启动子进程前删除残留的 `admin.sock` / `origin.sock` | 进程意外退出（SIGKILL、崩溃）会留下 unix 套接字文件，nginx 重新绑定会失败；管理进程是运行目录的唯一属主，启动时清理 |

模板与 Lua 的其余固定约定：路由变量（`$ov_origin_uri`、`$ov_origin_host`、`$ov_origin_sni`）用 `geo` 声明；共享字典 `ov_state` 4m、`ov_sizes` 32m、`ov_usage` 32m、`ov_metrics` 16m、`ov_runtime` 64k；渲染值经 `nginxToken` 校验（拒绝引号、换行、分号、注释符），凭证只进 `stores.lua`。配置键的完整清单见[部署说明](../ops/DEPLOY.md#46-点播服务)，以 `internal/edge/config.go` 的 `Config` 为准。

---

## 11. 测试

三层测试，全部以真实代码为对象：

1. **Lua 单元测试**：`internal/edge/openresty/t/` 下的纯模块测试（路径、URL 鉴权、Referer、播放列表、S3 签名、源站防护），`t/run.sh` 用 `resty` 命令运行（`OPENRESTY_RESTY` 指定解释器）。`go test` 的 `TestLuaUnits`（`internal/edge/openresty/lua_test.go`）在 `make test` 中调用同一批测试。其中 `t/diff_test.lua` 是差分测试：`t/oracle/` 保存热路径函数加速前的实现（冻结不改），每个函数用固定种子的随机输入与之比对 5 万次，共约 100 万次比较；改这些函数时先让它通过。`net/http` 会合并重复的响应头并折叠头名大小写，所以响应头的这两点另有基于原始报文的测试（`wire_headers_openresty_test.go`）。
2. **集成测试**：`internal/edge/edgetest` 的 harness 为每个用例启动真实的管理进程与 OpenResty（假 VOD 控制面 + fs 存储，独立的 `/tmp` 运行目录），用例在 `internal/edge/*_openresty_test.go`，从上一代 Go 数据面的用例逐条迁移（缓存、TTL、Range、条件请求、鉴权、播放列表、任务、用量、重启等）。找不到 OpenResty 时 harness 以 `t.Skip` 跳过；清理时断言本实例没有残留 nginx 进程。
3. **端到端**：`internal/e2e` 启动管理进程走真实监听端口，同样在没有 OpenResty 时跳过。

`make openresty`（`scripts/build-openresty.sh`）从源码构建 OpenResty 到 `./bin/openresty`，约 5 分钟；集成测试按 `OPENVAAS_TEST_OPENRESTY`、`OPENVAAS_OPENRESTY`、`PATH` 与常见安装位置的顺序查找可执行文件，并要求 `-V` 输出含 `openresty` 或 `ngx_lua`（普通 nginx 不合格）。

---

## 12. 保留的回退路径

`engine: embedded` 选择上一代 Go 数据面（`internal/edge/node.go` 按 `Config.Engine` 分派），保留一个发布周期用于生产回退；两种引擎实现同一个 `Node` 接口，共享配置解析、控制面客户端与用量账本。移除事项记录在 [TODO](../../TODO.md)。`cache.fill_timeout` 只由该引擎读取。
