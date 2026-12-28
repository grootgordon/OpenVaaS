# OpenVaaS 控制台

一体化运行时，打开 [VOD 控制台](http://127.0.0.1:8080/console/) 管理点播，打开 [MPS 控制台](http://127.0.0.1:8090/console/) 独立处理媒体。两个服务复用前端、会话网关和账号接口。只承担计算任务的 Worker 不提供控制台。

## 切换语言

登录页和登录后的顶栏右上角都有地球图标。点击后可选择「简体中文」或「English」，当前页面会立即切换。新浏览器默认使用简体中文。主动选择后，浏览器将语言代码保存在当前站点的 `localStorage`（`openvaas.console.locale`）。刷新或退出登录后仍会保留，端口不同的 MPS 和 VOD 控制台分别记忆。禁用本地存储时仍可切换，刷新后恢复默认语言。

语言选择适用于控制台、表单、日期和点播内嵌预览。资源名称、接口字段名、接口文档原文、原始响应和日志保持原样。

## 登录与权限

- 演示环境使用[快速开始](../../README.zh-CN.md#快速开始)中的普通账号。仅在本机演示时，可用 `openvaas-root` 与 `openvaas-root-secret` 验证管理员流程。对外部署必须替换默认密钥。
- 普通用户使用 AK/SK 登录后管理本账号的资源。`readonly` 密钥只能查询，不能创建密钥、上传、重投或导出播放签名密钥。服务账号不能登录。
- 管理员进入「用户管理」，在已启用的普通用户所在行点「管理资源」。页面上方显示当前账号，点击「切换用户」退出该账号的管理视图。MPS 另提供全局任务和存储端点白名单。启用审计后可查看操作日志。
- 登录使用同源 POST。浏览器通过分服务的 HttpOnly、SameSite=Strict 会话 Cookie 维持登录状态，访问密钥不会写入浏览器存储。服务端保存密钥摘要，每次请求重新校验账号、密钥和权限，再通过签名 OpenAPI 执行。退出时注销服务端会话。
- 会话位于 API 进程内，8 小时后失效。重启后重新登录，多副本需要会话保持。通过 HTTPS 提供控制台，反向代理保留 Host 和 Origin。不要将临时播放地址、API 响应或凭证粘贴到工单中。

## 点播工作流

![点播概览](../assets/vod-overview.png)

1. 在「概览」检查域名、初始用量和模板。点击「上传视频」，选择 `standard` 模板组并按需勾选首帧封面。大于 16 MiB 的文件自动分片。上传中断后可点击「继续上传」，或从待上传卡片重新选择原始文件。浏览器在 HTTPS 或本机安全上下文中按分片长度和 SHA-256 校验，跳过已确认的相同分片。缺少 Web Crypto 时会重新传输所有分片。
2. 在「视频管理」切换卡片和列表，按标题、标签、描述、分类或状态过滤。打开视频查看基本信息、转码、截图和源文件。播放预览支持自动码率和单档切换。
3. 在「处理任务」排查转码、截图与 URL 拉取。拉取时使用允许访问的 HTTP(S) 地址。「事件回调」中可以设置业务接收端，检查失败原因，并对失败事件重投。重投使用当前接收端和原事件 ID。
4. 在「模板与水印」维护处理参数，在「播放域名」配置回源与鉴权。确认 DNS 已经指向 Edge 后，再检查刷新、预热和用量。「访问密钥」用于签发和轮换，SK 仅在创建时显示一次。
5. 「接口调试台」调用当前实例的真实接口，可复制 TypeScript 或 Python 示例。复制代码里的敏感字段以占位符表示，应在自己的后端从安全来源读取。操作前确认账号和参数。

[查看视频库](../assets/vod-library.png) · [查看播放详情](../assets/vod-playback.png) · [业务交付清单](VOD-DELIVERY.md)

## 媒体处理工作流

选择已登记的存储桶和已存在的对象路径，从「提交任务」开始。先尝试媒体信息提取，再选择已有模板与独立的输出路径转码。在「任务管理」查看输出、进度和错误。「管道管理」可配置并发和通知，「工作流」用来编排多步骤处理。参见 [MPS 指南](../api/API-MPS.md) 和[实机概览](../assets/mps-overview.png)。

## 前端开发

前端使用 React、TypeScript、Ant Design 6 和 Vite。[内嵌资源](../../web/console/static)随 Go 二进制交付，播放器使用随包提供的 hls.js 或浏览器原生 HLS。运行服务无需安装 Node.js。

在仓库根目录运行 `make run` 启动后端。首次从源码运行前先执行 `make openresty`，构建依赖见[本地联调](DEPLOY.md#本地联调)。另一个终端使用 Node.js 24 运行以下命令。

```sh
cd web/console
npm ci
OPENVAAS_CONSOLE_SERVICE=VOD npm run dev
```

MPS 调试直接执行 `npm run dev`。开发代理分别使用 `OPENVAAS_VOD_ENDPOINT` 和 `OPENVAAS_MPS_ENDPOINT`。请求表单来自 `docs/contract/`，响应类型来自 TypeScript SDK。接口变更后在根目录运行 `make gen`，更新前端或嵌入契约后执行 `make console` 和 `make build`。

### 新增界面语言

1. 在 [语言包目录](../../web/console/src/locales) 复制 `en-US.ts`，按语言标签命名并翻译。保留 `Messages` 类型，构建会按 `zh-CN.ts` 检查字段和函数签名。带变量或复数的句子在语言包内用函数表达。
2. 在 [i18n.tsx](../../web/console/src/i18n.tsx) 的 `languages` 中注册语言标签、本地名称、Ant Design 语言包和文案，按需导入对应的 Day.js 语言。登录页和工作区共用此列表。
3. 在组件中通过 `useLocale()` 读取文案和格式化函数。仅翻译显示标签，保留传给 API 的枚举值和参数名。执行 `make console` 和 `make build`，再检查两种服务的界面。

### 浏览器验证

安装 Chrome 后，在 `web/console` 下使用隔离测试账号设置 `OPENVAAS_ACCESS_KEY_ID` 和 `OPENVAAS_ACCESS_KEY_SECRET`。按需设置两个服务端点。

```sh
npm run smoke
npm run smoke:vod
OPENVAAS_SMOKE_VIDEO=/absolute/path/to/movie.mp4 npm run smoke:vod
# HTTPS 或本机回环地址，使用超过 16 MiB 的视频，主动中断第二片并检查续传
OPENVAAS_SMOKE_VIDEO=/absolute/path/to/large.mp4 OPENVAAS_SMOKE_RESUME=1 npm run smoke:vod
```

前两条检查登录、资源页、移动布局、中英文切换、语言偏好、表单校验和退出。第三条会上传本地视频、自动转码、验证 HLS 播放并清理本次创建的视频，需完整权限和默认模板组。
