# OpenVaaS 媒体处理控制台

控制台由 MPS API 进程提供，入口为 [http://127.0.0.1:8090/console/](http://127.0.0.1:8090/console/)。一体化启动和独立部署使用同一份前端。仅运行 worker 的进程不提供控制台。VOD 继续使用原有页面。

## 登录与权限

- 使用普通用户的 AK/SK 登录即可管理该用户的任务、管道、模板、工作流、存储桶、通知和密钥。只读密钥只能进行查询，服务账号无法登录。
- 管理员可在平台管理中创建用户、启停普通用户、切换资源所属用户、查询全部任务、查看存储端点白名单。白名单由服务配置 `storage.endpoint_allowlist` 维护。操作审计入口仅在启用了审计接口时显示。
- 登录时通过同源 POST 校验密钥。浏览器使用 HttpOnly、SameSite=Strict 的会话 Cookie。后端按原密钥重新校验账号、密钥状态和权限，签名后经现有 OpenAPI 网关执行请求。退出登录会注销服务端会话。
- 会话保存在 API 进程内，8 小时后失效，重启后需要重新登录。多副本部署时请让同一会话的请求到达同一实例。生产入口使用 HTTPS，并保留 Host 和 Origin。请勿将本地演示凭证用于生产。

## 前端开发

采用 React、TypeScript、Ant Design 6 和 Vite。已构建的 [内嵌资源](../../web/console/static) 随 Go 二进制发布。仅运行服务无需安装 Node.js。

从仓库根目录启动 MPS 后，在另一个终端使用 Node.js 24 运行以下命令。

```sh
cd web/console
npm ci
npm run dev
```

开发服务器将 `/console/api/` 代理到本机 8090 端口。参数表单来自 `docs/contract/`，响应类型来自生成的 TypeScript SDK。工作流拓扑和复杂媒体配置可用 JSON 编辑。调试台直接操作当前账号的资源，提供 TypeScript 和 Python 调用示例。

更改 Go 接口后在仓库根目录执行 `make gen`。更改前端或其依赖的契约后执行 `make console`，将更新的静态文件与源码一起提交。重新运行 `make build` 即可嵌入新界面。

在已安装 Chrome 的环境中设置 `OPENVAAS_MPS_ENDPOINT`、`OPENVAAS_ACCESS_KEY_ID` 和 `OPENVAAS_ACCESS_KEY_SECRET`，使用普通用户密钥执行 `npm run smoke`，可验证登录、各资源页、移动布局和退出登录。该命令在 `web/console` 目录下运行。
