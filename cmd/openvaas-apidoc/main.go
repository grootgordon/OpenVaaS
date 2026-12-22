// Command openvaas-apidoc prints the OpenAPI action index of every service
// as Markdown. It registers the actions on bare servers, so no database or
// object store is needed.
//
//	go run ./cmd/openvaas-apidoc > docs/API-ACTIONS.md
package main

import (
	"fmt"
	"os"

	"github.com/grootgordon/OpenVaaS/internal/mps"
	"github.com/grootgordon/OpenVaaS/internal/vod"
	"github.com/grootgordon/OpenVaaS/pkg/identity"
	"github.com/grootgordon/OpenVaaS/pkg/openapi"
)

func main() {
	out := os.Stdout
	fmt.Fprintln(out, "# OpenVaaS OpenAPI 动作索引")
	fmt.Fprintln(out)
	fmt.Fprintln(out, "本文件由 `go run ./cmd/openvaas-apidoc` 生成，列出各服务注册的全部动作。")
	fmt.Fprintln(out, "参数与示例见 [API-MPS.md](API-MPS.md) 与 [API-VOD.md](API-VOD.md)。")
	fmt.Fprintln(out)

	mpsSrv := openapi.NewServer("MPS", mps.APIVersion, nil)
	mps.RegisterActions(mpsSrv, nil)
	section(out, "MPS 媒体处理（openmps）", mpsSrv)

	vodSrv := openapi.NewServer("VOD", vod.APIVersion, nil)
	vod.RegisterActions(vodSrv, nil)
	section(out, "VOD 视频点播（openvod）", vodSrv)

	idSrv := openapi.NewServer("IAM", identity.AdminVersion, nil)
	identity.RegisterAdminActions(idSrv, nil, nil)
	section(out, "用户与访问密钥（MPS 与 VOD 均提供）", idSrv)
}

func section(out *os.File, title string, srv *openapi.Server) {
	fmt.Fprintf(out, "## %s\n\n", title)
	fmt.Fprintf(out, "API 版本：`%s`。请求方式：HTTP POST（表单参数）或 GET（查询串），响应 JSON。\n\n", srv.Version)
	fmt.Fprintln(out, "| 动作 | 身份 | 说明 |")
	fmt.Fprintln(out, "|---|---|---|")
	for _, a := range srv.Actions() {
		fmt.Fprintf(out, "| `%s` | %s | %s |\n", a.Name, authName(a.Auth), a.Doc)
	}
	fmt.Fprintln(out)
}

func authName(l openapi.AuthLevel) string {
	switch l {
	case openapi.AuthUser:
		return "用户 / 服务账号 / root"
	case openapi.AuthService:
		return "服务账号 / root"
	case openapi.AuthRoot:
		return "root"
	}
	return "无需签名"
}
