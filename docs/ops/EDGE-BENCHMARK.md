# OpenVaaS 边缘数据面性能基线

> 由 `./scripts/bench-edge.sh`（`make bench-edge`）产生，加载器为 `cmd/openvaas-edge-bench`，不涉及 `ab`。
> 两个数据面引擎——`openresty`（nginx + LuaJIT，[ADR 0037](../adr/0037-openresty-edge.md)）与 `embedded`（上一代 Go 数据面，回退用）——用同样的存储、域名配置和参数先后压测。
> **当前两张表是在有其他负载的机器上测的**（测量期间无关进程占 2～3 个核，见各表的 context）。吞吐与延迟两列因此偏低，不要用于容量估算；以 cpu ms/req 为准，空闲机器上的重测见 [TODO](../../TODO.md)。
> 转码基线见 [BENCHMARK.md](BENCHMARK.md)，该页由 `make bench` 整页生成；本页的数字用 `BENCH_OUT=<目录> ./scripts/bench-edge.sh` 重新生成后手工更新。

## 方法

- 被测对象：本机 `./bin/openvaas-edge`，`engine` 分别为 `openresty` 和 `embedded`。存储是本地 fs store：20 个 1 MiB 分片、一个 3 路变体的 master 播放列表（528 字节）、一个 2 KiB 对象。没有控制面，域名配置来自持久化的 `domains.json`。
- 两个域名：`bench-plain.test`（无 URL 鉴权）和 `bench-auth.test`（URL 鉴权类型 a），缓存规则都是 `all 3600`。OpenResty 引擎取出厂默认的 worker 数（`workers: 0`，每个 CPU 一个），`BENCH_WORKERS` 可改。
- 每个引擎按顺序跑四个场景，前三个先预热缓存：
  1. **segment 1MiB hit (200c)**：单个 1 MiB 分片缓存命中，200 连接，15 秒。
  2. **signed playlist (200c)**：带有效签名的播放列表，200 连接，15 秒。每个请求都要验签、取回播放列表、改写子 URI 并带上准确的 `Content-Length`。
  3. **small 2KiB hit (200c)**：2 KiB 对象缓存命中，无鉴权，200 连接，15 秒。点播流量里请求数最多的是这类小对象。
  4. **cold 20x1MiB (50c)**：停止边缘进程、清空缓存目录、重启后，50 连接请求 20 个冷分片，10 秒。
- 加载器复用 keep-alive 连接，req/s 与 MB/s 按实际墙钟时间计算（MB/s 为 10^6 字节每秒），延迟为请求发起至响应体读完。
- **cpu ms/req**：测量窗口内服务端进程树（管理进程，OpenResty 引擎再加 nginx master 与全部 worker）消耗的 CPU 时间除以请求数。**req/s/core** 是用它折算的单核吞吐。
- **context**：测量期间每秒采样一次 1 分钟负载均值，以及不属于本次压测的同用户进程的 CPU 占比（"foreign cpu"）。

### 环境

- CPU：Intel(R) Core(TM) i7-4770HQ CPU @ 2.20GHz（8 逻辑核）
- 内存：16 GB
- 系统：darwin/amd64（macOS 12.7.6）
- Go：go1.27.4（`openvaas-edge` 与加载器）
- OpenResty：openresty/1.31.9.1，源码构建（`make openresty`）
- 流量只走回环（loopback），无 TLS；源站是本机文件系统上的合成内容；加载器与被测服务同机

## 结果

第一次运行，2026-12-26T12:04:19Z：

| 引擎 | 场景 | req/s | MB/s | p50 (ms) | p90 (ms) | p99 (ms) | cpu ms/req | req/s/core | errors |
|---|---|---|---|---|---|---|---|---|---|
| `openresty` | segment 1MiB hit (200c) | 1867.9 | 1958.6 | 83.6 | 200.9 | 296.1 | 1.28 | 782 | 0 |
| `openresty` | signed playlist (200c) | 8331.8 | 21.8 | 19.0 | 49.1 | 81.6 | 0.34 | 2921 | 0 |
| `openresty` | small 2KiB hit (200c) | 13501.7 | 27.7 | 8.0 | 36.2 | 83.8 | 0.20 | 5020 | 0 |
| `openresty` | cold 20x1MiB (50c) | 1689.8 | 1771.9 | 7.6 | 88.2 | 179.2 | 1.36 | 737 | 0 |
| `embedded` | segment 1MiB hit (200c) | 1917.7 | 2009.9 | 100.7 | 162.4 | 266.8 | 1.62 | 617 | 0 |
| `embedded` | signed playlist (200c) | 9646.5 | 25.3 | 17.8 | 37.5 | 62.7 | 0.33 | 2994 | 0 |
| `embedded` | small 2KiB hit (200c) | 9636.4 | 19.7 | 17.8 | 36.1 | 62.4 | 0.30 | 3323 | 10 |
| `embedded` | cold 20x1MiB (50c) | 1524.8 | 1598.8 | 22.8 | 61.0 | 137.8 | 1.59 | 629 | 0 |

context：`openresty` 四个场景的 foreign cpu 平均为 277%、273%、238%、278%，负载均值 11 至 37；`embedded` 为 182%、249%、258%、252%，负载均值 32 至 43。

第二次运行，2026-12-26T12:06:43Z：

| 引擎 | 场景 | req/s | MB/s | p50 (ms) | p90 (ms) | p99 (ms) | cpu ms/req | req/s/core | errors |
|---|---|---|---|---|---|---|---|---|---|
| `openresty` | segment 1MiB hit (200c) | 1875.0 | 1966.1 | 86.6 | 201.6 | 270.3 | 1.29 | 774 | 0 |
| `openresty` | signed playlist (200c) | 8370.3 | 21.9 | 19.7 | 45.6 | 77.0 | 0.35 | 2873 | 0 |
| `openresty` | small 2KiB hit (200c) | 11069.6 | 22.7 | 10.1 | 43.1 | 111.2 | 0.21 | 4827 | 0 |
| `openresty` | cold 20x1MiB (50c) | 1576.2 | 1652.8 | 5.5 | 123.0 | 284.4 | 1.38 | 726 | 0 |
| `embedded` | segment 1MiB hit (200c) | 1915.9 | 2009.0 | 96.6 | 180.4 | 297.7 | 1.53 | 653 | 0 |
| `embedded` | signed playlist (200c) | 8913.5 | 23.3 | 18.9 | 41.5 | 71.8 | 0.35 | 2872 | 0 |
| `embedded` | small 2KiB hit (200c) | 9719.2 | 19.9 | 17.8 | 36.6 | 58.2 | 0.30 | 3286 | 0 |
| `embedded` | cold 20x1MiB (50c) | 1370.0 | 1436.6 | 23.1 | 65.0 | 146.8 | 1.56 | 639 | 0 |

context：`openresty` 四个场景的 foreign cpu 平均为 249%、295%、314%、268%，负载均值 29 至 65；`embedded` 为 214%、235%、257%、275%，负载均值 48 至 63。

两次运行的 cpu ms/req 相差在 6% 以内。errors 是传输层错误，最多 10 次（占比约 0.01%），所有拿到响应的请求都是 200。

## 读法与局限

- **以 cpu ms/req 为准**。它取自服务端进程树自己的 CPU 时间，受同机其他负载影响小：一次在较空闲机器上的中间测量（请求路径优化完成之后、响应头与日志阶段精简之前）得到带签名播放列表 0.33 ms、小对象 0.20 ms，与上表一致。req/s、p50 这些墙钟指标在有负载的机器上明显偏低，也随负载波动：空闲时同样的配置下，大对象场景约 2300 req/s、2.4–2.5 GB/s，小对象约 20000 req/s。
- **请求路径优化前后**（cpu ms/req，`openresty`）：

  | 场景 | 优化前 | 现在 | `embedded`（与现在同批测量） |
  |---|---|---|---|
  | segment 1MiB hit | 1.31–1.35 | 1.28–1.29 | 1.53–1.62 |
  | signed playlist | 0.66–0.71 | 0.34–0.35 | 0.33–0.35 |
  | small 2KiB hit | 0.22–0.23 | 0.20–0.21 | 0.30 |
  | cold 20x1MiB | 1.23–1.25 | 1.36–1.38 | 1.56–1.59 |

  优化前的数字来自同一台机器空闲时的两次运行。优化内容是给热路径上的纯 Lua 函数加快速路径、每个请求只做一次决策、播放列表的子请求不再重复决策和过滤响应头，对外行为不变。冷分片一行两个引擎都比空闲时高，是这批测量的负载造成的。
- **带签名的播放列表两种引擎持平**：改写后的播放列表保持准确的 `Content-Length`（播放器兼容性，尤其是原生 HLS 实现的要求），为此经一次缓冲子请求取回；优化后 `openresty` 每请求 0.34–0.35 ms，`embedded` 为 0.33–0.35 ms。优化前这里是 `openresty` 的短板（每请求 CPU 约为 `embedded` 的 2.3 倍）。
- **小对象 `openresty` 更省**：每请求 0.20–0.21 ms，`embedded` 为 0.30 ms，低约 30%。
- **大对象**：分片命中 `openresty` 每请求 1.28–1.29 ms，`embedded` 为 1.53–1.62 ms；空闲时两者的吞吐都到回环和内存拷贝的带宽上限（约 2.4–2.5 GB/s），那不是数据面的处理上限。
- **这些数字不能外推**：没有网卡、没有 TLS、没有多机拓扑，回环延迟远低于真实网络；源站是本机文件系统，不存在真实回源带宽。容量规划要在真实硬件、真实片源和真实网络上重跑：`BENCH_OUT=<目录> ./scripts/bench-edge.sh`，并发与时长用 `BENCH_HIT_CONCURRENCY`、`BENCH_HIT_DURATION` 等环境变量调整。重测时先确认机器空闲（context 行的 foreign cpu 接近 0）。
