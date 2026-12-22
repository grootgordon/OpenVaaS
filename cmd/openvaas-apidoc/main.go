// Command openvaas-apidoc generates the API artifacts of the OpenVaaS
// services from the typed action registry: the action index, the contract
// snapshot, and (as the generator grows) the OpenAPI document, the
// Markdown reference, the TypeScript types and the SDK sources.
//
//	go run ./cmd/openvaas-apidoc             # print the action index
//	go run ./cmd/openvaas-apidoc -write       # regenerate the committed artifacts
//
// It registers the actions on bare servers, so no database or object store
// is needed.
package main

import (
	"bytes"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/grootgordon/OpenVaaS/internal/mps"
	"github.com/grootgordon/OpenVaaS/internal/vod"
	"github.com/grootgordon/OpenVaaS/pkg/audit"
	"github.com/grootgordon/OpenVaaS/pkg/contract"
	"github.com/grootgordon/OpenVaaS/pkg/identity"
	"github.com/grootgordon/OpenVaaS/pkg/openapi"
)

func main() {
	write := flag.Bool("write", false, "write the generated artifacts into the repository instead of printing the action index")
	flag.Parse()

	mpsSrv, vodSrv, idSrv := registries()
	if !*write {
		printIndex(mpsSrv, vodSrv, idSrv)
		return
	}
	root, err := contract.ModuleRoot(".")
	if err != nil {
		log.Fatal(err)
	}
	writeFile(filepath.Join(root, "docs", "api", "API-ACTIONS.md"), func() []byte { return indexMarkdown(mpsSrv, vodSrv, idSrv) })

	generate(root, mpsSrv)
	generate(root, vodSrv)
	generateIdentity(root, idSrv)
}

func registries() (*openapi.Server, *openapi.Server, *openapi.Server) {
	mpsSrv := openapi.NewServer("MPS", mps.APIVersion, nil)
	mps.RegisterActions(mpsSrv, nil)
	audit.RegisterActions(mpsSrv, nil)

	vodSrv := openapi.NewServer("VOD", vod.APIVersion, nil)
	vod.RegisterActions(vodSrv, nil)

	idSrv := openapi.NewServer("Identity", identity.AdminVersion, nil)
	identity.RegisterAdminActions(idSrv, nil, nil)

	return mpsSrv, vodSrv, idSrv
}

func generateIdentity(root string, srv *openapi.Server) {
	docs, err := contract.LoadDocs(root, "pkg/identity")
	if err != nil {
		log.Fatal(err)
	}
	full := contract.Build(srv, docs)
	raw, err := contract.Snapshot(full)
	if err != nil {
		log.Fatal(err)
	}
	writeFile(filepath.Join(root, "docs/contract/identity.json"), func() []byte { return raw })
	admin := contract.BuildIdentityAdmin(srv, docs)
	for _, a := range []*contract.Document{contract.BuildPublic(srv, docs), admin} {
		name := strings.ToLower(a.Service)
		api, err := contract.OpenAPI(a)
		if err != nil {
			log.Fatal(err)
		}
		writeFile(filepath.Join(root, "docs/openapi", name+".openapi.json"), func() []byte { return api })
		writeFile(filepath.Join(root, "sdk/typescript/src", name+"-types.ts"), func() []byte { return contract.TypeScript(a) })
		writeFile(filepath.Join(root, "sdk/typescript/src", name+".ts"), func() []byte { return contract.TypeScriptSDK(a) })
	}
}

func generate(root string, srv *openapi.Server) {
	name := strings.ToLower(srv.Service)
	docs, err := contract.LoadDocs(root, "internal/"+name, "pkg/ffmpeg", "pkg/openapi")
	if err != nil {
		log.Fatal(err)
	}
	snapshot, err := contract.Snapshot(contract.Build(srv, docs))
	if err != nil {
		log.Fatal(err)
	}
	writeFile(filepath.Join(root, "docs", "contract", name+".json"), func() []byte { return snapshot })

	doc := contract.BuildPublic(srv, docs)
	openapi, err := contract.OpenAPI(doc)
	if err != nil {
		log.Fatal(err)
	}
	writeFile(filepath.Join(root, "docs", "openapi", name+".openapi.json"), func() []byte { return openapi })
	writeFile(filepath.Join(root, "docs", "api", "API-"+srv.Service+"-REFERENCE.md"), func() []byte { return contract.Markdown(doc) })
	// Keep the original filenames for existing MPS imports.
	prefix := ""
	if name != "mps" {
		prefix = name + "-"
	}
	writeFile(filepath.Join(root, "sdk", "typescript", "src", prefix+"types.ts"), func() []byte { return contract.TypeScript(doc) })

	goTypes, goActions, err := contract.GoSDK(doc)
	if err != nil {
		log.Fatal(err)
	}
	writeFile(filepath.Join(root, "sdk", "go", prefix+"types.go"), func() []byte { return goTypes })
	writeFile(filepath.Join(root, "sdk", "go", prefix+"actions.go"), func() []byte { return goActions })
	writeFile(filepath.Join(root, "sdk", "python", "openvaas", name+".py"), func() []byte { return contract.PythonSDK(doc) })
	writeFile(filepath.Join(root, "sdk", "typescript", "src", name+".ts"), func() []byte { return contract.TypeScriptSDK(doc) })
	for path, content := range contract.JavaSDK(doc) {
		writeFile(filepath.Join(root, "sdk", "java", "src", "main", "java", path), func() []byte { return content })
	}
	fmt.Printf("%s contract: %d public typed actions\n", srv.Service, len(doc.Actions))
}

func writeFile(path string, content func() []byte) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile(path, content(), 0o644); err != nil {
		log.Fatal(err)
	}
	fmt.Println("wrote", path)
}

func printIndex(mpsSrv, vodSrv, idSrv *openapi.Server) {
	_, _ = os.Stdout.Write(indexMarkdown(mpsSrv, vodSrv, idSrv))
}

func indexMarkdown(mpsSrv, vodSrv, idSrv *openapi.Server) []byte {
	var buf bytes.Buffer
	fmt.Fprintln(&buf, "# OpenVaaS OpenAPI 动作索引")
	fmt.Fprintln(&buf)
	fmt.Fprintln(&buf, "本文件由 `go run ./cmd/openvaas-apidoc -write` 生成，列出 MPS、VOD 的用户动作和账号管理动作。")
	fmt.Fprintln(&buf, "参数与示例见 [API-MPS.md](API-MPS.md) 与 [API-VOD.md](API-VOD.md)。")
	fmt.Fprintln(&buf)
	section(&buf, "MPS 媒体处理（openmps）", mpsSrv, true)
	section(&buf, "VOD 视频点播（openvod）", vodSrv, true)
	section(&buf, "账号管理（MPS 与 VOD 均提供）", idSrv, false)
	return buf.Bytes()
}

func section(buf *bytes.Buffer, title string, srv *openapi.Server, publicOnly bool) {
	fmt.Fprintf(buf, "## %s\n\n", title)
	fmt.Fprintf(buf, "API 版本：`%s`。请求方式：HTTP POST（表单参数）或 GET（查询串），响应 JSON。\n\n", srv.Version)
	fmt.Fprintln(buf, "| 动作 | 身份 | 说明 |")
	fmt.Fprintln(buf, "|---|---|---|")
	for _, a := range srv.Actions() {
		if publicOnly && a.Auth != openapi.AuthUser {
			continue
		}
		fmt.Fprintf(buf, "| `%s` | %s | %s |\n", a.Name, authText(a.Auth), a.Doc)
	}
	fmt.Fprintln(buf)
}

func authText(level openapi.AuthLevel) string {
	switch level {
	case openapi.AuthNone:
		return "无需签名"
	case openapi.AuthUser:
		return "用户"
	case openapi.AuthService:
		return "服务账号"
	case openapi.AuthRoot:
		return "平台管理员"
	}
	return level.String()
}
