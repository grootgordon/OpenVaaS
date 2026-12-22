# Admin 接口参考（生成）

> 本文件由 `go run ./cmd/openvaas-apidoc -write` 从 Go 契约类型生成，请勿手改。
> [密钥管理与接入示例](SDK.md#管理访问密钥)

- 服务：Admin，版本 `2015-05-01`
- MPS 和 VOD 均提供账号接口。使用 V1 签名，建议使用 HTTP POST 表单。
- 使用平台管理员密钥签名。管理用户密钥时须指定 `UserId`。

## 动作

### Other

#### CreateAccessKey

Creates an access key with full or readonly scope.

身份：平台管理员

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `UserId` | integer | 是 | UserID selects the key owner for administrators only. |
| `Name` | string | 否 | Name is a note about the key's purpose. |
| `Scope` | string | 否 | Scope is full (the default) or readonly. A readonly key may only call query actions. |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `AccessKey` | AccessKeyDTO | AccessKey is the created key. Its secret is only returned here. |

#### CreateUser

Creates a user with an initial access key.

身份：平台管理员

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `UserName` | string | 是 | UserName is the name of the user; it is unique. |
| `Role` | string | 否 | Role is user (the default) or service. |
| `UserId` | integer | 否 | UserID is an explicit user id. The platform assigns one (1001 and up) when it is 0. |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `User` | UserDTO | User is the created user. |
| `AccessKey` | AccessKeyDTO | AccessKey is the first access key. Its secret is only returned here. |
| `ProvisioningWarning` | string | ProvisioningWarning is set when the user exists but its resources could not be provisioned yet; provisioning is retried on first use. |

#### DeleteAccessKey

Deletes an access key.

身份：平台管理员

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `UserId` | integer | 是 | UserID is the user the key belongs to. Only root passes it. |
| `TargetAccessKeyId` | string | 是 | TargetAccessKeyID is the key to delete. |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |

#### DeleteUser

Deletes a user and all of its access keys.

身份：平台管理员

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `UserId` | integer | 是 | UserID is the user to delete. |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |

#### GetUser

Queries a user by id or name.

身份：平台管理员

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `UserId` | integer | 否 | UserID is the user to return. |
| `UserName` | string | 否 | UserName is the user to return when UserID is 0. |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `User` | UserDTO | User is the user. |

#### ListAccessKeys

Lists access keys without their secrets.

身份：平台管理员

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `UserId` | integer | 是 | UserID is the user whose keys are listed. Only root passes it. |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `AccessKeys` | AccessKeyDTO[] | AccessKeys are the keys of the user. |

#### ListUsers

Lists users.

身份：平台管理员

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `PageNo` | integer | 否 | PageNo is the page number, starting at 1. |
| `PageSize` | integer | 否 | PageSize is the page size; 20 by default. |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `Users` | UserDTO[] | Users are the users of this page. |
| `Total` | integer | Total is the number of users. |
| `PageNo` | integer | PageNo is the page number of this page. |
| `PageSize` | integer | PageSize is the page size of this page. |

#### UpdateAccessKey

Enables or disables an access key.

身份：平台管理员

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `UserId` | integer | 是 | UserID is the user the key belongs to. Only root passes it. |
| `TargetAccessKeyId` | string | 是 | TargetAccessKeyID is the key to update. |
| `Status` | string | 是 | Status is Active or Disabled. |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |

#### UpdateUser

Enables, disables or renames a user.

身份：平台管理员

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `UserId` | integer | 是 | UserID is the user to update. |
| `Status` | string | 否 | Status is Active or Disabled; the current status when omitted. |
| `NewUserName` | string | 否 | NewUserName is the new name; the current name when omitted. |

| 返回字段 | 类型 | 说明 |
|---|---|---|
| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |
| `User` | UserDTO | User is the updated user. |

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

### UserDTO

| 字段 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `UserId` | integer | 是 |  |
| `UserName` | string | 是 |  |
| `Role` | string | 是 |  |
| `Status` | string | 是 |  |
| `CreateTime` | time | 是 |  |
| `UpdateTime` | time | 是 |  |
