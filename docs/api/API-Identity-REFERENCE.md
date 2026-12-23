# Identity 接口参考（生成）

> 本文件由 `go run ./cmd/openvaas-apidoc -write` 从 Go 契约类型生成，请勿手改。
> [密钥管理与接入示例](SDK.md#管理访问密钥)

- 服务：Identity，版本 `2015-05-01`
- MPS 和 VOD 均提供账号接口。使用 V1 签名，建议使用 HTTP POST 表单。
- 公共参数包括 `Action`、`Version`、`AccessKeyId`、`Signature`、`SignatureNonce` 和 `Timestamp`。使用用户访问密钥签名，请求在该用户账号下执行。

## 动作

### Other

#### CreateAccessKey

Creates an access key with full or readonly scope.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `Name` | string | 否 | Name is a note about the key's purpose. |
| `Scope` | string | 否 | Scope is full (the default) or readonly. A readonly key may only call query actions. |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `AccessKey` | AccessKeyDTO | AccessKey is the created key. Its secret is only returned here. |

#### DeleteAccessKey

Deletes an access key.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `TargetAccessKeyId` | string | 是 | TargetAccessKeyID is the key to delete. |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |

#### ListAccessKeys

Lists access keys without their secrets.

身份：用户

无参数。

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `AccessKeys` | AccessKeyDTO[] | AccessKeys are the keys of the user. |

#### UpdateAccessKey

Enables or disables an access key.

身份：用户

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `TargetAccessKeyId` | string | 是 | TargetAccessKeyID is the key to update. |
| `Status` | string | 是 | Status is Active or Disabled. |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |

## 类型

### AccessKeyDTO

| 字段 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `AccessKeyId` | string | 是 |  |
| `AccessKeySecret` | string | 否 |  |
| `Status` | string | 是 |  |
| `Name` | string | 否 | Name is the note about the key's purpose. |
| `Scope` | string | 是 | Scope is full or readonly. |
| `LastUsedTime` | time \| null | 否 | LastUsedTime is when the key last authenticated a request. |
| `CreateTime` | time | 是 |  |
| `UserId` | integer | 是 |  |
