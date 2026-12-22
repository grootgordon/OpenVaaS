# S3 兼容性摸底清单（M0）

> 依据：DESIGN-PLATFORM.md 5.3。目标是"统一用 S3 兼容 SDK 接入，同时覆盖 MinIO 和云厂商的 OSS、S3、COS"。
> 本清单记录平台用到（和将用到）的每一项 S3 行为、当前实现方式、在真实 MinIO 上的验证状态，
> 以及接入云厂商时需要复核的点。验证日期：2026-12-22。
>
> 复现命令：`make test-minio`（脚本起一个全新 MinIO，`go test -p 1 ./...` 全绿即通过；
> 单独验证一致性套件：`scripts/test-minio.sh ./pkg/storage/ -run TestStoreConformance -v`）。

## 1. 结论

- 客户端统一为 **minio-go v7**，凭证是静态 AK/SK（V4 签名），无厂商特有调用。
- 平台只用**单键操作** + 标准 S3 语义（建桶、PUT/GET/HEAD/DELETE、前缀列举、服务端拷贝、V4 预签名）。
  刻意不用的能力见第 4 节。
- 真实 MinIO 上全套集成测试通过（`internal/e2e`、`internal/mps`、`internal/vod`、`pkg/storage` 一致性套件的
  `reals3` 后端）——这是首次在真实对象存储上回归（修 ARCHITECTURE.md 第 11 节"真实对象存储未实测"项的 MinIO 部分）。
- 云厂商（OSS / S3 / COS）真桶验证需要真实凭证，列为**用户事项**，不阻塞；逐项复核清单见第 5 节。

## 2. 平台用到的操作与实现方式

| 操作 | 实现方式（minio-go） | 一致性套件覆盖 | 真实 MinIO 验证 |
|---|---|---|---|
| 建桶 | `MakeBucket`，先 `BucketExists` 保证幂等 | ✓（重复建桶） | ✓ |
| 桶存在 | `BucketExists` | ✓（存在 / 不存在） | ✓ |
| 上传（已知大小） | `PutObject` 带 size | ✓ | ✓ |
| 上传（未知大小，size=-1） | `PutObject` 未知大小走**分片上传** | ✓ | ✓ |
| 下载 | `GetObject` | ✓ | ✓ |
| Range 读 | `GetObject` + `SetRange`（含后缀区间、越界返回 ErrInvalidRange） | ✓（三种区间 + 越界） | ✓ |
| 条件读 | 客户端先 `StatObject` 拿 ETag 比较，返回 ErrNotModified | ✓（IfNoneMatch） | ✓ |
| 元信息 | `StatObject` | ✓（大小、ContentType） | ✓ |
| 删除 | `RemoveObject`（幂等：删除不存在的对象不报错） | ✓（重复删除） | ✓ |
| 列目录 | `ListObjects`（`Recursive: true`、前缀、MaxKeys 1000，channel 消费端截断 limit） | ✓（前缀、limit、全量） | ✓ |
| 拷贝 | `CopyObject`（桶内 + 跨桶） | ✓ | ✓ |
| 预签名 URL | `PresignedGetObject` / `PresignedPutObject`（**SigV4** 查询串签名） | ✓（仅 S3 后端） | ✓ |

## 3. 寻址与签名

| 项 | 平台做法 | 说明 |
|---|---|---|
| 寻址方式 | `path_style` 配置项：`true` 路径式（`endpoint/bucket/key`），`false` 虚拟主机式（`bucket.endpoint/key`） | 默认 `true`。MinIO、自建场景几乎都用路径式；云厂商大多默认虚拟主机式但两者都支持。**按端点区分配置已具备**（每个存储实例一份 `S3Config`） |
| 签名版本 | SigV4（minio-go 默认，`credentials.NewStaticV4`） | 不使用 V2。OSS 的 S3 兼容端点同时接受 V4 |
| HTTPS | `use_ssl` 按存储实例配置 | 按端点区分配置已具备 |
| 区域 | `region` 按存储实例配置；MinIO 任意值均可 | 预签名 URL 里会带 `X-Amz-Credential` 的 region，云厂商要求与桶实际区域一致 |

## 4. 刻意不用的能力（兼容性风险的来源）

DESIGN-PLATFORM.md 5.3：不依赖任何一家特有的能力。

- 存储类型 / 生命周期规则 / 厂商特有加密头（SSE-C/KMS）——不用。
- 跨桶复制的服务端配置——不用（跨桶用 `CopyObject`）。
- 批量删除接口（`DeleteObjects` 多键）——不用，逐个 `RemoveObject`。
- 对象标签、版本控制、合法持有——不用。
- 上传回调（OSS 的 x-oss-callback）——不用。
- 分片上传的显式管理（ListParts / AbortMultipartUpload）——目前只经 minio-go 的自动分片；M1 的自有桶登记探测（5.2）会显式用到一次"写-读-列-删"，不直接操作分片 API。

## 5. 云厂商真桶复核清单（需要真实凭证，用户事项）

按 5.3 的验证内容，接入每家时逐项复核：

1. **寻址方式**：该厂商的 S3 兼容端点是否接受路径式；虚拟主机式的通配符证书是否覆盖 `<bucket>.<endpoint>`。
2. **签名版本**：SigV4 是否被接受；region 取值要求（OSS 的兼容端点区域写法）。
3. **建桶约束**：建桶的区域参数（`MakeBucketOptions{Region: …}` 目前留空，部分厂商要求显式区域）、桶名全局唯一冲突的表现。
4. **分片上传**：未知大小 `PutObject` 的最小分片阈值、CompleteMultipartUpload 的行为差异（部分厂商 ETag 与单段 PUT 不同，注意平台不依赖 ETag 做合并）。
5. **拷贝**：跨桶 `CopyObject` 是否被兼容端点支持（部分厂商只允许同账号拷贝——平台登记的自有桶都是业务方自己的，属同账号）。
6. **列目录**：1000 键以上 `ListObjects` 的分页行为、`MaxKeys` 的尊重程度（平台的截断在客户端，`ListJobs` 类大目录靠前缀缩小）。
7. **错误码映射**：`mapErr` 认 `NoSuchKey` / `NoSuchBucket` / `ResourceNotFound` / `NotFound`；验证该厂商缺失对象时的实际错误码。
8. **预签名**：V4 预签名在该厂商的有效性（部分厂商要求签名里带 region 才通过）。

## 6. 已知差异与决定

| 项 | 现状 | 决定 |
|---|---|---|
| ETag | 上传返回的 ETag 去掉了引号；分片上传的 ETag 带 `-N` 后缀（MinIO 与 S3 一致） | 平台不依赖 ETag 格式，仅作透明字符串传递（条件读用精确比较） |
| LastModified | 上传后用本地时间回填（S3 不在 PUT 响应里返回） | 展示用途；准确性靠后续 HEAD |
| 条件读 | 客户端模拟（先 Stat 再比较），非原生的 `If-None-Match` 304 | 回源缓存语义已够用；不在 S3 侧依赖 304 |
| Content-Type | 未指定时按扩展名猜（平台侧表） | 保持；与各厂商默认值差异无关 |

## 7. 后续动作

- M1 的 `RegisterBucket` 登记探测（写、读、列目录、删各一次）把上面第 2 节的操作组合成登记时的验收，不兼容的存储在登记时报错（5.2）。
- 云厂商验证结果回填到第 5 节。
