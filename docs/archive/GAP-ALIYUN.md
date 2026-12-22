# 对标阿里云 MPS / VOD：差距与取舍

> **历史记录** · 保留当时的方案、编号与结论。当前约定见[文档中心](../README.md)。

> **基准**：OpenVaaS `149c69c`；阿里云帮助中心在线文档（Mts/2014-06-18、Vod/2017-03-21），查阅日期 2026-12-22。
> **口径**：借鉴阿里云的领域模型和接口风格，**不做 1:1 兼容**；**不做 RAM / STS**，多租户 + 每个业务方独立 AK/SK 即可。
> 所以本文回答的是"阿里云有什么、我们有什么、哪些要补、哪些不做"，而不是"还差多少个接口"。
> **顺序**：已定为 MPS 优先——MPS 先独立交付，公共部分一次做好，VOD 随后接入。第 9 节的优先级按这个顺序标注。
> 后续设计见 [DESIGN-PLATFORM.md](DESIGN-PLATFORM.md)，文中 `G-xx` 指向第 9 节的差距清单。

---

## 1. 结论

OpenVaaS 现在是一个**能跑通全链路的最小模型**：上传 → 转码 → 播放，MPS 独立、VOD 以 MPS 为底座、自带 CDN 边缘、多租户隔离，
112 个动作，`go test ./...` 全部通过。它和阿里云的主要差距不在接口数量，而在三件事：

1. **接入体系还不存在。** 接口没有类型化契约，只有 Go 客户端和 CLI；没有多语言 SDK、上传 SDK、播放器 SDK，也没有在线调试。
2. **控制台是演示页。** 3 个页签（视频、分类、域名），用 AccessKey 登录并在浏览器里签名，离"基本管理"差十来个页面。
3. **接口契约没有定稿。** 码率单位不一致、时间格式没有约定、3 个参数收了不生效、没有限流和审计。业务方一旦接入，这些就很难再改。

能力面上，常规点播需要的东西（转码模板组、多码率 HLS、截图与雪碧图、HLS 标准加密、URL 鉴权、刷新预热、回调）已经有了。
没有的主要是审核与 AI、私有加密与 DRM、存储分级、数据看板，以及几项上生产必需的能力：域名证书与 HTTPS、断点续传、单路转码完成通知。

路线已定为 **MPS 优先**。MPS 对外交付之前，除了接入体系的公共部分，还有三类自身的问题要解决：存储接入（业务方怎么登记自己的桶）、
引擎加固（稳定性、画质）、作业分发（换到 MySQL 之后怎么把作业发给 worker），见第 7 节。

| 维度 | 阿里云 | OpenVaaS | 取舍 |
|---|---|---|---|
| 产品形态 | MPS、VOD 两个产品 + CDN + RAM + STS | 一套代码：MPS、VOD、边缘节点 + 租户 | 一致，保持 |
| OpenAPI | MPS 97 个、VOD 196 个动作；V1/V3 签名；限流；审计；在线调试 | MPS 43 个、VOD 60 个、租户管理 9 个；V1 签名；无限流与审计 | 定契约、补限流与审计，动作按需增补 |
| 作业分发 | 管道调度，消息队列通知 | worker 轮询数据库领作业，靠数据库写锁保证不重复 | 已定：Redis 队列，worker 拉取 |
| 控制台 | 租户控制台 + MPS 控制台 | 3 个页签的演示页 | 重做为 Web 控制台，先做 MPS 的页面 |
| SDK | 服务端 8 种语言；上传 SDK；播放器 SDK | Go 客户端 + CLI | 先做 4 种语言 SDK，再补上传 SDK、Web 播放器 |
| 媒体处理 | 转码、窄带高清、音视频增强、倍速、AI、数字水印 | 转码、截图、媒体信息、内容分析 | 常规转码够用；审核与 AI 按需 |
| 安全 | Referer、UA、IP、URL 鉴权、远程鉴权、私有加密、DRM | Referer、URL 鉴权、HLS 标准加密 | 补证书管理与 HTTPS，其余按需 |
| 账号权限 | RAM 用户、角色、策略 + STS | 租户 + AK/SK | 保持简版，不引入 RAM |

---

## 2. 能力对比与取舍

### 2.1 媒体处理（MPS）

| 能力 | 阿里云 MPS | OpenMPS | 取舍 |
|---|---|---|---|
| 封装格式 | 视频：HLS、DASH、CMAF、MP4、FLV、MOV、MKV 等；动图：GIF、WebP | mp4、hls（ts / fmp4 分片）、flv、mkv、webm、mov、ts 及常见音频 | 保持；DASH、动图按需求 |
| 视频编码 | H.264、H.265、H.266、AV1、VP9、AVS2 等 | H.264、H.265、VP9、VP8、AV1、MPEG-4 | 保持 |
| 码率控制 | VBR、CBR、ABR、CRF | 固定码率（含 Maxrate / Bufsize）与 CRF | 保持 |
| 画面处理 | 去隔行、像素级裁切与贴边、HDR、高位深 | 等比缩放后补边或裁切、旋转 | 去隔行、HDR 在 MPS 阶段补；其余按需求 |
| 窄带高清、音视频增强、倍速转码 | 有 | 无 | 暂不做 |
| 媒体信息 | 有 | 有 | 保持 |
| 简单剪辑 | 剪辑、拼接、提取音视频、开板关板、混音、去标 | 按时间段剪辑、去掉音轨或视频轨 | 拼接按需求 |
| 截图 | 单张、采样、平均、指定时间点；雪碧图；WebVTT；关键帧；首帧黑屏检测 | 普通截图、雪碧图 | MPS 阶段补 WebVTT；其余按需求 |
| 水印 | 图片（含动图）、文字，可存为模板 | 图片、文字，可存为模板 | 保持 |
| 字幕 | 硬字幕、打包字幕 | 无 | 按需求 |
| 打包 | HLS、DASH、CMAF，可自定义分片 | 多码率 HLS 主播放列表 | 保持 |
| 加密 | HLS 标准加密、阿里云私有加密 | HLS AES-128 标准加密 | 保持；私有加密、DRM 按需求 |
| 视频 AI、数字水印 | 智能生产、智能标签、智能审核、视频 DNA、版权与溯源水印 | 无 | 审核按需接入，其余不做 |
| 模板 | 自定义转码模板、水印模板，系统预置模板 | 转码、截图、水印模板的增删改查 | 保持 |
| 管道 | 多管道、倍速管道、优先级、并发配额 | 管道启停、作业优先级 0–9、Webhook 通知 | 保持；MPS 阶段补并发配额 |
| 工作流 | DAG，可由对象存储上传事件自动触发，消息队列通知 | DAG（转码、截图、媒体信息、分析），启停，Webhook 通知 | 保持 |
| 作业管理 | 提交、查询、遍历、取消 | 提交、查询、遍历、取消 | 保持 |
| 通知 | 消息队列 | HTTP Webhook（HMAC 签名、重试、落库可查） | 保持 Webhook；补通知记录的查询与重发 |
| 用量统计 | 有 | 无接口 | 按需求 |

### 2.2 视频点播（VOD）

VOD 的各项完善排在 VOD 接入阶段，下表的取舍不变。

| 能力 | 阿里云 VOD | OpenVOD | 取舍 |
|---|---|---|---|
| 上传方式 | 控制台、PC 客户端、上传 SDK、对象存储 SDK 直传、URL 拉取、流式拉取、存量媒资注册、上传加速 | 上传凭证 + 上传网关（单次、表单、分片），URL 拉取 | 保持经网关上传；补断点续传、存量媒资登记 |
| 上传凭证 | 对象存储临时凭证，默认 3000 秒，客户端直传对象存储 | 上传网关令牌，默认 6 小时 | 保持 |
| 存储 | 多存储地址、自有 Bucket 接入、分级存储、解冻、删源文件 | 每租户一个桶 | 删源文件建议补；分级存储按需求 |
| 媒资管理 | 音视频、图片、辅助媒资、分类；搜索协议（指定字段、精确、模糊、范围、滚动翻页）；批量更新；完整状态机 | 音视频、图片、辅助文件、三级分类；关键字搜索；5 种状态 | 补筛选能力、审核状态 |
| 媒体处理 | 转码模板组、截图模板、动图、水印、工作流（审核与转码编排）、预处理 | 转码模板组（镜像到 MPS）、水印、截图、多码率 HLS；`WorkflowId` 只存不用 | 保持；补工作流、取消任务 |
| 转码完成通知 | 单路完成 + 全部完成 | 仅全部完成 | 补单路完成 |
| 审核 | 智能审核、人工审核，审核状态联动播放与转码 | 只有 `Blocked` 状态，没有接口 | 人工屏蔽建议补；智能审核按需求 |
| 视频 AI | DNA、标签、智能封面、翻译、字幕提取与擦除、去图标 | 无 | 按需求 |
| 访问控制 | Referer、UA、IP 黑白名单、URL 鉴权、远程鉴权 | Referer、URL 鉴权（A / B / C） | 按需求 |
| 视频加密 | 私有加密、HLS 标准加密、DRM | HLS AES-128 标准加密 | 保持；DRM 按需求 |
| 分发加速 | 域名接入、回源、缓存、HTTPS 与证书、性能优化、QUIC、边缘脚本、刷新预热、离线下载 | 域名管理、9 类配置函数、刷新预热、自带边缘节点 | 补证书管理与 HTTPS，其余按需求 |
| 数据 | 流量、带宽、QPS、命中率、回源、实时数据、访问日志、存储与转码用量 | 域名小时流量、日用量（存储、转码、CDN） | 补带宽曲线、访问日志 |
| 播放 | 播放地址、播放凭证、STS、阿里云播放器 SDK | `GetPlayInfo`、`GetVideoPlayAuth`、演示播放页 | 接口保持，做播放器 SDK |
| 播放质量 | 播放指标、实时监控、会话追溯 | 无 | 播放器 SDK 上报后再做 |
| 事件通知 | HTTP 回调、消息队列回调，23 类事件 | HTTP 回调，6 类事件 | 保持通道，补事件 |
| 多应用 | 账号内按应用隔离 | 无 | 不做，租户就是隔离单位 |
| 计费 | 按量付费、资源包、账单 | 计量与配额 | 按需求 |
| 云剪辑、短视频 SDK | 有 | 无 | 不做 |

### 2.3 账号与权限

| | 阿里云 | OpenVaaS |
|---|---|---|
| 身份 | 主账号、RAM 用户、角色 | 租户（业务方）、平台管理员、服务账号 |
| 凭证 | 永久 AK/SK、STS 临时凭证 | AK/SK |
| 授权 | 策略：动作级 + 资源级 + 条件 | 动作级身份：user / service / root |
| 隔离 | 账号隔离 + 多应用 | 每租户一个对象桶，所有查询带租户条件 |
| 配额 | 资源包、限额 | 每租户存储量与每月转码时长（只有配置文件默认值） |

现有模型已经满足"每个业务方独立 AK/SK"，不需要再引入策略体系。要补的是四点：两个服务的身份库是分开的（G-01，MPS 上线前就要做成共用）、
AK 没有名称和用途信息（G-02）、配额没有接口（G-03，随 VOD 接入）、没有限流和审计（G-04）。

---

## 3. OpenAPI

### 3.1 协议与网关

| 能力 | 阿里云 | OpenVaaS | 取舍 |
|---|---|---|---|
| 签名 | V1（HMAC-SHA1）与 V3（ACS3-HMAC-SHA256） | V1，算法与阿里云一致 | 保持 V1，不做 V3 |
| 临时凭证 | STS 临时 AK/SK + SecurityToken | 无；`SecurityToken` 参数被接受但不校验 | 不做；播放用 PlayAuth，控制台用 AK/SK 登录 |
| 授权 | RAM 用户、角色、策略 | 三种身份级别 | 保持简版 |
| 限流 | 每个接口有单用户 QPS 上限（如 `GetPlayInfo` 360 次/秒、`SubmitTranscodeJobs` 30 次/秒） | 无 | 做：按租户 × 动作限流 |
| 审计 | 操作审计 | 无 | 做：操作日志 + 查询接口 |
| 幂等 | `ClientToken`、`SessionId` | MPS 有 `ClientRequestId`，但并发重复时返回 500（G-42）；VOD 没有 | MPS 先修掉；VOD 接入时补上 |
| 接口元数据 | 机器可读的元数据，支撑在线调试与 SDK 示例生成 | `/api/actions` 只列动作名 | 做：类型化契约 + 生成器 |
| 版本 | 产品与地域各自的服务地址，多版本 | 单服务地址 + `Version` 参数 | 保持 |
| 响应约定 | `RequestId`；列表包一层对象；时间 `yyyy-MM-ddTHH:mm:ssZ` | `RequestId`；列表是数组；时间随 Go 默认序列化 | 保持自有风格，但写成规范冻结下来 |

### 3.2 覆盖情况

| | OpenVaaS | 阿里云 | 动作同名 | 改了名的对应接口 | 阿里云当前列表里没有的 |
|---|---|---|---|---|---|
| MPS | 43 | 97 | 17 | 17 | 9 |
| VOD | 60 | 196 | 40 | 14 | 6 |

同名只说明动作名相同。抽查的同名接口里，参数或返回结构基本都有差异，例如：

- `CreateUploadVideo`：分类字段是 `CategoryId`（阿里云 `CateId`），`Title` 可选（阿里云必填）。
- `GetPlayInfo`：格式取值 `hls`（阿里云 `m3u8`），`Bitrate` 是 Mbps 字符串（阿里云 Kbps 字符串）。
- `SubmitTranscodeJobs`：返回 `TranscodeTaskList`（阿里云返回 `TranscodeTaskId` 和 `TranscodeJobs`）。
- MPS `QueryJobList`：作业状态是 `Success` / `Fail`（阿里云 `TranscodeSuccess` / `TranscodeFail`）。

既然不追求兼容，这些差异不用改；但文档里"对齐阿里云""与阿里云 SDK 兼容"的说法不准确，应改成"借鉴阿里云，签名算法一致，接口不互通"（G-28）。

### 3.3 MPS 动作对照

| OpenVaaS | 阿里云对应 | 备注 |
|---|---|---|
| `SubmitJobs` | `SubmitJobs` | 作业状态取值不同 |
| `SubmitTranscodeJob` | — | 扩展 |
| `SubmitSnapshotJob` | `SubmitSnapshotJob` | |
| `SubmitMediaInfoJob` | `SubmitMediaInfoJob` | |
| `SubmitAnalysisJob` | `SubmitAnalysisJob` | 语义不同：阿里云分析适用哪些预置模板，OpenVaaS 做场景、黑场、静音、响度分析 |
| `QueryJobList` | `QueryJobList` | 阿里云截图、媒体信息、分析作业另有查询接口，OpenVaaS 一个接口查所有类型 |
| `QueryJob` | — | 扩展 |
| `ListJobs` | `ListJob` | |
| `CancelJob` | `CancelJob` | |
| `AddTranscodeTemplate` | `AddTemplate` | |
| `UpdateTranscodeTemplate` | `UpdateTemplate` | |
| `DeleteTranscodeTemplate` | `DeleteTemplate` | |
| `ListTranscodeTemplate` | `SearchTemplate` | |
| `QueryTranscodeTemplateList` | `QueryTemplateList` | |
| `AddSnapshotTemplate` | — | 扩展（阿里云的截图参数内联在提交接口里） |
| `UpdateSnapshotTemplate` | — | 扩展 |
| `DeleteSnapshotTemplate` | — | 扩展 |
| `ListSnapshotTemplate` | — | 扩展 |
| `QuerySnapshotTemplateList` | — | 扩展 |
| `AddWatermarkTemplate` | `AddWaterMarkTemplate` | 大小写不同；配置字段名不同（`Position`、`OffsetX` 对 `ReferPos`、`Dx`） |
| `UpdateWatermarkTemplate` | `UpdateWaterMarkTemplate` | |
| `DeleteWatermarkTemplate` | `DeleteWaterMarkTemplate` | |
| `ListWatermarkTemplate` | `SearchWaterMarkTemplate` | |
| `QueryWatermarkTemplateList` | `QueryWaterMarkTemplateList` | |
| `AddPipeline` | `AddPipeline` | 阿里云的通知走消息队列，OpenVaaS 走 Webhook |
| `UpdatePipeline` | `UpdatePipeline` | |
| `DeletePipeline` | `DeletePipeline` | |
| `ListPipeline` | — | 扩展 |
| `SearchPipeline` | `SearchPipeline` | |
| `QueryPipelineList` | `QueryPipelineList` | |
| `AddMediaWorkflow` | `AddMediaWorkflow` | 阿里云新建即激活、可按上传事件触发；OpenVaaS 默认未激活、只能手动提交 |
| `UpdateMediaWorkflow` | `UpdateMediaWorkflow` | |
| `DeleteMediaWorkflow` | `DeleteMediaWorkflow` | |
| `ActivateMediaWorkflow` | `ActivateMediaWorkflow` | |
| `DeactivateMediaWorkflow` | `DeactivateMediaWorkflow` | |
| `ListMediaWorkflow` | `QueryMediaWorkflowList` | |
| `SearchMediaWorkflow` | `SearchMediaWorkflow` | |
| `ListMediaWorkflowExecution` | `ListMediaWorkflowExecutions` | |
| `QueryMediaWorkflowJob` | `QueryMediaWorkflowExecutionList` | |
| `SubmitMediaWorkflowJob` | `SubmitMediaWorkflowJob` | 阿里云旧接口，当前 API 概览已不列出 |
| `CreateBucket` | `BindInputBucket`、`BindOutputBucket` | |
| `ListBuckets` | `ListAllMediaBucket` | |
| `DeleteBucket` | `UnbindInputBucket`、`UnbindOutputBucket` | |

阿里云 MPS 还有 61 个动作是 OpenVaaS 没有的：4 个是按作业类型的查询接口和工作流触发模式，其余 57 个属于媒体库、智能标签、审核、视频 DNA、数字水印、智能生产和自定义库，对应 2.1 节里"按需求"或"不做"的能力。

### 3.4 VOD 动作对照

| 分类 | OpenVaaS | 阿里云对应 | 备注 |
|---|---|---|---|
| 上传 | `CreateUploadVideo` | `CreateUploadVideo` | 凭证类型不同：对象存储临时凭证对上传网关令牌 |
| 上传 | `RefreshUploadVideo` | `RefreshUploadVideo` | |
| 上传 | `CreateUploadImage` | `CreateUploadImage` | |
| 上传 | `CreateUploadAttachedFile` | `CreateUploadAttachedMedia` | |
| 上传 | `UploadMediaByURL` | `UploadMediaByURL` | 传参与返回结构不同 |
| 上传 | `GetURLUploadInfo` | `GetURLUploadInfos` | |
| 媒资 | `GetVideoInfo` | `GetVideoInfo` | |
| 媒资 | `GetVideoInfos` | `GetVideoInfos` | |
| 媒资 | `UpdateVideoInfo` | `UpdateVideoInfo` | 分类字段名不同 |
| 媒资 | `DeleteVideo` | `DeleteVideo` | 阿里云支持批量，以及"是否删源文件和转码流" |
| 媒资 | `DeleteVideos` | — | 扩展 |
| 媒资 | `ListVideos` | `GetVideoList` | |
| 媒资 | `SearchMedia` | `SearchMedia` | 阿里云有搜索协议，OpenVaaS 是关键字匹配 |
| 媒资 | `GetMediaInfo` | — | 扩展，最接近 `GetMezzanineInfo` |
| 媒资 | `GetImageInfo` | `GetImageInfo` | |
| 媒资 | `UpdateImageInfo` | `UpdateImageInfos` | |
| 媒资 | `DeleteImage` | `DeleteImage` | |
| 媒资 | `ListImages` | — | 扩展 |
| 媒资 | `GetAttachedFileInfo` | `GetAttachedMediaInfo` | |
| 媒资 | `ListAttachedFiles` | — | 扩展 |
| 媒资 | `UpdateAttachedFileInfo` | `UpdateAttachedMediaInfos` | |
| 媒资 | `DeleteAttachedFiles` | `DeleteAttachedMedia` | |
| 媒资 | `AddCategory` | `AddCategory` | 字段名不同（`CategoryId`、`CategoryName` 对 `CateId`、`CateName`） |
| 媒资 | `UpdateCategory` | `UpdateCategory` | 同上 |
| 媒资 | `DeleteCategory` | `DeleteCategory` | 同上 |
| 媒资 | `GetCategories` | `GetCategories` | 同上 |
| 媒体处理 | `CreateTranscodeTemplateGroup` | `AddTranscodeTemplateGroup` | |
| 媒体处理 | `UpdateTranscodeTemplateGroup` | `UpdateTranscodeTemplateGroup` | |
| 媒体处理 | `DeleteTranscodeTemplateGroup` | `DeleteTranscodeTemplateGroup` | |
| 媒体处理 | `ListTranscodeTemplateGroups` | `ListTranscodeTemplateGroup` | |
| 媒体处理 | `GetTranscodeTemplateGroup` | `GetTranscodeTemplateGroup` | |
| 媒体处理 | `AddWatermark` | `AddWatermark` | |
| 媒体处理 | `UpdateWatermark` | `UpdateWatermark` | |
| 媒体处理 | `DeleteWatermark` | `DeleteWatermark` | |
| 媒体处理 | `GetWatermark` | `GetWatermark` | |
| 媒体处理 | `ListWatermark` | `ListWatermark` | |
| 媒体处理 | `SubmitTranscodeJobs` | `SubmitTranscodeJobs` | 返回结构不同 |
| 媒体处理 | `GetTranscodeTask` | `GetTranscodeTask` | |
| 媒体处理 | `ListTranscodeTask` | `ListTranscodeTask` | |
| 媒体处理 | `SubmitSnapshotJob` | `SubmitSnapshotJob` | |
| 媒体处理 | `ListSnapshotJob` | `ListSnapshots` | 语义不同：阿里云返回截图图片，OpenVaaS 返回截图任务 |
| 播放与回调 | `GetPlayInfo` | `GetPlayInfo` | 格式取值、码率单位不同 |
| 播放与回调 | `GetVideoPlayAuth` | `GetVideoPlayAuth` | 有效期参数名与返回结构不同 |
| 播放与回调 | `SetMessageCallback` | `SetMessageCallback` | 鉴权算法不同，见第 4 节 |
| 播放与回调 | `GetMessageCallback` | `GetMessageCallback` | |
| CDN | `AddVodDomain` | `AddVodDomain` | |
| CDN | `UpdateVodDomain` | `UpdateVodDomain` | |
| CDN | `DeleteVodDomain` | `DeleteVodDomain` | |
| CDN | `GetVodDomain` | `DescribeVodDomainDetail` | |
| CDN | `ListVodDomain` | `DescribeVodUserDomains` | |
| CDN | `BatchSetVodDomainConfigs` | `BatchSetVodDomainConfigs` | |
| CDN | `DescribeVodDomainConfigs` | `DescribeVodDomainConfigs` | |
| CDN | `RefreshVodObjectCaches` | `RefreshVodObjectCaches` | |
| CDN | `PreloadVodObjectCaches` | `PreloadVodObjectCaches` | |
| CDN | `DescribeVodRefreshTasks` | `DescribeVodRefreshTasks` | |
| CDN | `DescribeVodPreloadTasks` | — | 扩展 |
| CDN | `DescribeVodDomainUsageData` | `DescribeVodDomainUsageData` | |
| CDN | `DescribeVodPlayerAccessKey` | `GetAppPlayKey` | |
| CDN | `SetVodPlayerAccessKey` | `SetAppPlayKey` | |
| CDN | `DescribeVodUsageData` | — | 扩展，最接近 `DescribeVodStorageData`、`DescribeVodTranscodeData` |

### 3.5 阿里云有而 OpenVaaS 没有的，怎么取舍

| 能力 | 阿里云接口 | 取舍 |
|---|---|---|
| 断点续传的分片管理、取消 URL 拉取任务 | `GetUploadDetails`、`DeleteMultipartUpload`、`CancelUrlUploadJobs` | 补：上传 SDK 需要 |
| 存量文件登记为媒资 | `RegisterMedia` | 补：迁移和批量导入要用 |
| 删源文件、删转码流、批量更新 | `DeleteMezzanines`、`DeleteStream`、`UpdateVideoInfos` | 补：转码后删源文件能明显省存储 |
| 设默认模板组、清除回调配置、刷新预热额度、带宽曲线 | `SetDefaultTranscodeTemplateGroup`、`DeleteMessageCallback`、`DescribeVodRefreshQuota`、`DescribeVodDomainBpsData` 等 | 补：控制台和接入都要用 |
| 域名证书与 HTTPS | `SetVodDomainCertificate` 等 5 个 | 补：浏览器在 HTTPS 页面里不能播 HTTP 地址 |
| 访问日志下载 | `DescribeVodDomainLog` | 补：排查播放问题要用 |
| 人工审核 | `CreateAudit`、`GetAuditHistory` | 补一个最小版本：屏蔽与恢复 |
| 工作流 | `SubmitWorkflowJob`、`GetWorkflowTask` | 补一个最小版本 |
| 存储分级、解冻 | `UpdateMediaStorageClass`、`RestoreMedia` | 按需求 |
| 动图、预处理 | `SubmitDynamicImageJob`、`SubmitPreprocessJobs` 等 | 按需求 |
| 智能审核、视频 AI | 审核与 AI 共约 28 个 | 按需求；接入时做成 MPS 的一种作业类型 |
| CDN 细分数据、播放质量、运营统计 | 共 27 个 | 播放器 SDK 有了上报之后再做 |
| 密钥管理服务、数字水印 | `GenerateKMSDataKey` 等 5 个 | 按需求 |
| 多应用 | `CreateAppInfo` 等 12 个 | 不做 |
| 云剪辑、多码率清单编辑 | 共 18 个 | 不做 |
| 直播转点播、资源组 | `ListLiveRecordVideo`、`ChangeResourceGroup` | 不做 |

### 3.6 OpenVaaS 自身的契约问题

这些和阿里云无关，是接入前必须处理的：

- **没有类型化契约**（G-05）。请求参数是写在闭包里的匿名结构体，返回值是 `map[string]any`，没有参数和返回的类型定义，所以生成不了 SDK、接口文档和前端类型。
- **单位与格式不统一**（G-06、G-07、G-15）。`GetPlayInfo` 的码率是 Mbps 字符串（`"1.500"`），回调里的码率是 bps 整数；时间字段直接序列化 Go 的 `time.Time`；VOD 的任务状态是小写（`success`），MPS 的作业状态是首字母大写（`Success`）。
- **收了不生效的参数**（G-08）。`SubmitTranscodeJobs.Priority` 没有传给 MPS；`CreateUploadVideo.StorageLocation` 没有被使用；公共参数 `SecurityToken` 不校验。
- **`WorkflowId` 只存不用**（G-10）。上传时可以指定，但从不执行。
- **VOD 缺几个动作**（G-11、G-12）：取消转码任务、单路转码完成事件、任务进度、设默认模板组、清除回调配置，列表的筛选条件也偏少。
- **VOD 提交类接口没有幂等键**（G-09）。
- **业务方没法登记自己的桶**（G-31）。存储凭证只能按平台配置的存储实例提供。
- **桶登记有隔离漏洞**（G-30）。普通租户可以在平台存储里登记任意名字的桶，先登记先得，见第 7 节。

---

## 4. 事件通知

| | 阿里云 | OpenVaaS |
|---|---|---|
| 通道 | HTTP 回调、消息队列回调 | HTTP 回调 |
| 事件 | 23 类 | 6 类 |
| 转码通知粒度 | 单路完成、全部完成 | 仅全部完成（G-13） |
| 鉴权 | `X-VOD-TIMESTAMP`、`X-VOD-SIGNATURE`，签名是 `md5(回调URL\|时间戳\|AuthKey)` | `X-OpenVaaS-Timestamp`、`X-OpenVaaS-Signature`，签名是 `HMAC-SHA1(AuthKey, 时间戳 + "\n" + body)` |
| 重试 | 失败后再试 2 次 | 指数退避，最多 5 次，落库可查 |
| 单次请求覆盖回调地址 | 支持 | 不支持 |

两处要注意：

- OpenVaaS 回调时还额外发了一组 `X-VOD-Timestamp`、`X-VOD-Signature` 头，文档注释写的是"阿里云兼容写法"，但算法是 HMAC-SHA1，和阿里云的 MD5 算法并不相同。按阿里云文档写验签的接入方会校验失败（G-14）。
- `FileUploadComplete` 在 OpenVaaS 里表示"辅助文件上传完成"，视频上传完成的事件叫 `UploadComplete`，名字容易误读（G-13）。

---

## 5. 控制台

| | 阿里云 | OpenVaaS |
|---|---|---|
| 登录 | RAM 身份，控制台使用临时凭证 | AccessKey 登录；密钥存在浏览器的 sessionStorage 里，请求在浏览器内签名 |
| VOD 页面 | 媒资库；配置管理（存储、分类、转码模板组、水印、工作流、回调）；分发加速（域名、刷新预热）；审核；数据服务；应用管理 | 视频（上传、列表、播放、转码、删除）、分类、域名（增删） |
| MPS 页面 | 媒体管理、转码、截图、水印、工作流、管道、消息与监控、用量查询 | 无 |
| 平台管理 | — | 无：平台管理员只能调接口 |

现状是单个手写的 HTML 文件，没有构建链和类型，扩到十几个页面会很难维护（G-16、G-17）。密钥放在浏览器里演示够用，给运营人员日常使用之前应收敛（G-18）。

---

## 6. SDK

| 类别 | 阿里云 | OpenVaaS |
|---|---|---|
| 服务端 SDK | Java、Go、PHP、Python、.NET、C++、TypeScript、Swift | Go 通用客户端（`pkg/openapi.Client`）和 CLI `ovaas` |
| 上传 SDK | 服务端：Java、Python、PHP、C/C++；客户端：Web、Android、iOS、小程序、鸿蒙 | 无 |
| 播放器 SDK | Web、Android、iOS、Flutter、鸿蒙，分内核与 UI 组件两层 | 一个演示播放页（hls.js 与原生 HLS） |
| 调试与示例 | 在线调试台，自动生成各语言 SDK 示例 | 无 |
| 文档 | 每个接口有多语言示例 | 手写的 Markdown |

这是和阿里云差距最大的一块（G-19）：接口本身已经够业务方完成主流程，但业务方现在只能自己拼签名请求。

---

## 7. MPS 自身的关键缺口

MPS 优先后，下面这些从"以后再说"变成了交付前要解决的。它们和阿里云无关，是对照代码查出来的。
设计见 [DESIGN-PLATFORM.md](DESIGN-PLATFORM.md) 的第 5、7、8 节。

**存储接入**

- **桶登记有隔离漏洞**（G-30）。普通租户调用 `CreateBucket` 可以登记任意名字的桶，只限制必须用默认存储；桶已经存在时直接成功；桶名是全局主键，先登记先得（`internal/mps/service.go`）。
  租户 A 抢先登记 `ovod-1005` 之后，能用转码作业读出租户 1005 的媒资。
- **没有接入方式**（G-31）。存储凭证只能按平台配置的存储实例提供，业务方没法登记自己的桶。

**稳定性与调度**（G-32、G-33、G-42）

- 没有作业超时，ffmpeg 挂死会一直占着并发位（`internal/mps/worker.go` 的 `runJob`）。
- 多输出作业的结果只在整体成功时写入，中途失败时已转完的输出没有记录；只有作业级的进度，没有每路输出的状态。
- 下载和上传都没有重试，没有磁盘空间检查，硬崩溃后留下的工作目录不清理；ffmpeg 日志随临时目录一起删除。
- 领取作业只按优先级和提交时间排序，没有管道并发配额，也没有租户公平性；`Priority` 只在 `SubmitJobs` 上校验。
- 分析作业的任何失败都被当成可重试，坏片源会白跑 3 次。
- 并发提交相同的 `ClientRequestId`，第二个请求得到 500。

**作业分发**（G-43）

- worker 轮询作业表领作业。现在不出问题，是因为 SQLite 的连接串带了 `_txlock=immediate`，所有 worker 排队一个个领。
- 换到 MySQL 后正确性不受影响，但普通查询不加锁，多个 worker 会同时看中同一行，互相等待。`FOR UPDATE SKIP LOCKED` 是锁读，不在生产数据库允许的范围内。
- 已定改为 **Redis 队列、worker 拉取**：队列只放作业 ID，worker 取到后按 ID 到数据库认领，不依赖任何锁。
- Redis 起步用单机，生产用集群（Cluster 模式）；worker 的数量不写死，按负载弹性扩缩。

**通知与工作流**（G-34、G-44）

- 排队中被取消的作业和回收器取消的作业都不发通知（`internal/mps/store.go` 的 `RequestCancel`、`ReapExpiredLeases`）。
- 通知在一个周期内串行投递，一个慢的回调会拖住其他；没有通知记录的查询和重发接口。
- 工作流执行不能取消，没有工作流级的完成事件，新建的工作流默认未激活。

**可观测**（G-35、G-46）

- 独立部署的 worker 进程不提供 HTTP，转码指标看不到（`cmd/openmps-worker/main.go`）。
- 耗时直方图上限是 60 秒，转码任务全部饱和；没有队列深度、租约过期、worker 心跳指标。
- worker 没有登记和心跳，看不到有哪些 worker 在线、各自的负载，弹性扩缩容没有依据。
- worker 收到退出信号会中断在跑的作业，作业重新入队后从零重跑（`internal/mps/worker.go` 的 `runJob`）；缩容和发布都会这样。

**身份与数据库**（G-36、G-37、G-45）

- 身份表的建表语句写在 Go 代码里，不在迁移文件里；启动引导不幂等，多进程同时启动会失败；worker 进程也会执行引导。
- 数据库层写死 SQLite，没有驱动抽象。建表语句有三处在 MySQL 上不能照搬：`FOR UPDATE SKIP LOCKED`（8.0.1 起才有）、TEXT 列带默认值（8.0.13 起才支持，且必须写成表达式）、
  `CREATE INDEX IF NOT EXISTS`（MySQL 不支持，是 MariaDB 的语法）。
- 生产 MySQL 只允许增删改查、事务、索引，严禁外键。现有建表语句没有外键，SQL 里也没有锁读，但没有自动检查；作业结果存在 TEXT 列里，MySQL 的 TEXT 最大 64KB，长片的分析结果可能超。

**画质**（G-38）

- 没有去隔行，探测到了隔行标记也不处理；帧率只用 `-r`，可变帧率片源的行为没有验证过。
- 只保留第一条音轨，字幕全部丢弃。
- BT.2020、HLG、PQ 的片源只换色彩矩阵，不调色，也不保留 HDR 标记。
- 多码率的主播放列表不写 `CODECS`。

**测试与工具**（G-39、G-40）

- 7 个 MPS 集成测试只覆盖主流程：没有租约过期、重试分类、转码失败、通知重试的测试；对象存储只在协议模拟服务上验证过。
- CLI 默认指向 VOD 的地址和版本号，调 MPS 要手动加两个参数。

---

## 8. VOD 与 MPS 的分层

OpenVaaS 已经采用了"VOD 编排、MPS 执行"的结构，这一点与阿里云一致：

- MPS 不感知 VOD，只认租户、桶、对象、模板、作业。
- VOD 通过 MPS 的 OpenAPI 提交作业，用服务账号加 `TenantId` 代租户操作。
- 转码模板组在写入时镜像成 MPS 转码模板（`internal/vod/transcode.go` 的 `syncGroup`）。
- 结果靠签名回调回传，另有每 30 秒一次的对账兜底。

需要补的是编排层自己的能力（G-10、G-11、G-23）：

- VOD 只用到了 MPS 的三类作业（转码、媒体信息、截图），MPS 的工作流和分析作业没有接进来，VOD 自己的 `WorkflowId` 也没有执行。
- 结果粒度是整个作业，没有单路流的进度和完成。
- `Priority` 没有透传，每个租户固定使用一条 MPS 管道。
- 模板镜像只在写入时同步，失败只记日志，没有对账。
- VOD 建桶用的存储和 MPS 登记的存储是否同一个后端，没有校验（G-41）。

这几项排在 VOD 接入阶段。

---

## 9. 差距清单

优先级按 MPS 优先的顺序标注：**P0** MPS 独立交付前必须完成；**P1** 之后的计划内工作（MPS 的"应该"项和 VOD 接入）；**P2** 按需求。

| 编号 | 差距 | 优先级 |
|---|---|---|
| G-01 | MPS 与 VOD 各有一套租户和 AK 表，同一业务方直连 MPS 需要另建一套 AK/SK | P0 |
| G-02 | AK 没有名称、用途范围和最后使用时间 | P0 |
| G-03 | 租户配额只能靠配置文件默认值，没有设置和查询接口 | P1 |
| G-04 | 没有限流，没有操作审计 | P0 |
| G-05 | 接口没有类型化契约，无法生成 SDK、文档和前端类型 | P0 |
| G-06 | VOD 码率单位不一致：播放接口 Mbps 字符串，回调 bps 整数 | P1 |
| G-07 | 时间字段的格式没有约定 | P0 |
| G-08 | VOD 的 `SubmitTranscodeJobs.Priority`、`CreateUploadVideo.StorageLocation`、公共参数 `SecurityToken` 被接受但不生效 | P1 |
| G-09 | VOD 提交类接口没有幂等键 | P1 |
| G-10 | VOD 的 `WorkflowId` 只存不用 | P1 |
| G-11 | VOD 缺取消转码任务、任务进度、单路转码完成事件、设默认模板组、清除回调配置、刷新预热额度、带宽曲线、域名证书管理、访问日志 | P1 |
| G-12 | VOD 列表的搜索与筛选能力弱 | P1 |
| G-13 | VOD 事件只有 6 类；辅助文件事件名 `FileUploadComplete` 易误读 | P1 |
| G-14 | VOD 回调的 `X-VOD-Signature` 被标成"阿里云兼容"，实际算法不同 | P1 |
| G-15 | VOD 播放接口与回调里同名字段的类型不一致 | P1 |
| G-16 | VOD 控制台只有 3 个页签，没有模板组、水印、刷新预热、回调、用量、任务页面 | P1 |
| G-17 | 控制台前端是单个手写 HTML，没有构建链和类型 | P0 |
| G-18 | 控制台密钥保存在浏览器里 | P0 |
| G-19 | 只有 Go 客户端：没有多语言 SDK、在线调试、多语言示例 | P0 |
| G-20 | MPS 转码缺 DASH、CMAF、动图、硬字幕、拼接、倍速 | P2 |
| G-21 | MPS 截图缺 WebVTT 输出（播放器进度条缩略图要用） | P0 |
| G-22 | 没有审核与 AI 作业 | P2 |
| G-23 | VOD 调用 MPS 时优先级不透传、管道固定、模板镜像无对账 | P1 |
| G-24 | 边缘节点只有一张全局证书（放在节点配置里），域名的 `https` 开关只改播放地址的协议 | P1 |
| G-25 | 没有 IP 与 UA 黑白名单、远程鉴权、gzip、HTTP/2 与 QUIC、命中率数据 | P2 |
| G-26 | HLS 加密密钥与播放列表同目录，只靠 URL 鉴权保护；没有私有加密与 DRM | P2 |
| G-27 | 没有播放质量数据和计费出账 | P2 |
| G-28 | 文档里"动作名与参数风格对齐阿里云""阿里云兼容写法"等表述不准确（README 已改；`API-MPS.md`、`API-VOD.md`、`ARCHITECTURE.md` 里还有） | P0 |
| G-29 | 真实对象存储、数据库、容器部署都没有实测过 | P0 |
| G-30 | 【安全】普通租户可在平台默认存储里登记任意名字的桶，先登记先得，能读到其他租户或尚未登记的桶 | P0 |
| G-31 | MPS 没有存储接入方式：存储凭证只能按平台配置的存储实例提供，业务方无法登记自己的桶 | P0 |
| G-32 | MPS 引擎稳定性：没有作业超时；多输出作业的结果只在整体成功时落库，没有每路输出的状态和进度；下载上传没有重试，没有磁盘空间检查；ffmpeg 日志不保留 | P0 |
| G-33 | MPS 调度：没有管道并发配额和租户公平性；`Priority` 只在 `SubmitJobs` 上校验 | P0 |
| G-34 | 取消的作业不发通知；通知串行投递，没有查询和重发接口 | P0 |
| G-35 | 独立部署的 worker 不暴露指标；耗时直方图上限 60 秒；没有队列深度、租约过期、worker 心跳指标 | P0 |
| G-36 | 身份表的建表语句写在 Go 代码里；启动引导不幂等，多进程同时启动会失败；worker 进程也执行引导 | P0 |
| G-37 | 数据库层写死 SQLite，没有驱动抽象；建表语句有三处在 MySQL 上不能照搬 | P0 |
| G-38 | MPS 画质：没有去隔行；只保留第一条音轨，字幕丢弃；HDR 不调色也不保留标记；主播放列表缺 `CODECS`；可变帧率没有验证 | P0 |
| G-39 | 测试只覆盖主流程（7 个集成测试）；对象存储只在协议模拟服务上验证过 | P0 |
| G-40 | CLI 默认指向 VOD 的地址和版本号，调 MPS 要手动加两个参数 | P0 |
| G-41 | VOD 建桶用的存储和 MPS 登记的存储是否同一个后端，没有校验 | P1 |
| G-42 | 并发提交相同的 `ClientRequestId`，第二个请求得到 500 | P0 |
| G-43 | MPS 作业分发依赖数据库写锁：换到 MySQL 后多个 worker 会互相等待，而生产数据库不允许锁读。已定改为 Redis 队列、worker 拉取 | P0 |
| G-44 | MPS 工作流：执行不能取消，没有工作流级完成事件，新建的工作流默认未激活 | P1 |
| G-45 | 数据库使用规范缺少自动检查（严禁外键、锁读、触发器等）；作业结果存在 TEXT 列，MySQL 上最大 64KB，长片的分析结果可能超 | P0 |
| G-46 | worker 没有登记和心跳，弹性扩缩容没有依据；退出时中断在跑的作业，缩容和发布会让长作业从零重跑 | P0 |

---

## 附：资料来源

- MPS：[API 概览](https://help.aliyun.com/zh/mps/developer-reference/api-mts-2014-06-18-overview)、[功能特性](https://help.aliyun.com/zh/mps/product-overview/features)
- VOD：[API 概览](https://help.aliyun.com/zh/vod/developer-reference/api-vod-2017-03-21-overview)、[API QPS 限制](https://help.aliyun.com/zh/vod/developer-reference/qps-limits-on-api-operations)、[操作指南概述](https://help.aliyun.com/zh/vod/user-guide/guide-overview)
- VOD 接入：[事件列表](https://help.aliyun.com/zh/vod/user-guide/events/)、[HTTP 回调](https://help.aliyun.com/zh/vod/user-guide/http-callbacks)、[获取播放凭证](https://help.aliyun.com/zh/vod/user-guide/use-playback-credentials-to-play-videos)、[上传地址和凭证](https://help.aliyun.com/zh/vod/user-guide/upload-urls-and-credentials)
- SDK：[SDK 下载](https://help.aliyun.com/zh/vod/developer-reference/sdk-overview-and-download)、[播放器 SDK](https://help.aliyun.com/zh/vod/developer-reference/overview-15)、[播放器 SDK 功能](https://help.aliyun.com/zh/vod/developer-reference/features)
- 签名：[V3 签名机制](https://help.aliyun.com/zh/sdk/product-overview/v3-request-structure-and-signature)
