package contract

import (
	"fmt"
	"sort"
	"strings"
)

// Markdown renders the contract as a Markdown interface reference: one
// section per action (parameters, response) and one per named type.
func Markdown(doc *Document) []byte {
	names := doc.Names()
	var b strings.Builder
	fmt.Fprintf(&b, "# %s 接口参考（生成）\n\n", doc.Service)
	b.WriteString("> 本文件由 `go run ./cmd/openvaas-apidoc -write` 从 Go 契约类型生成，请勿手改。\n")
	identity := doc.Service == "Admin" || doc.Service == "Identity"
	if identity {
		b.WriteString("> [密钥管理与接入示例](SDK.md#管理访问密钥)\n\n")
	} else {
		fmt.Fprintf(&b, "> 完整接入流程与示例见 [API-%[1]s.md](API-%[1]s.md)。\n\n", doc.Service)
	}
	fmt.Fprintf(&b, "- 服务：%s，版本 `%s`\n", doc.Service, doc.Version)
	if identity {
		b.WriteString("- MPS 和 VOD 均提供账号接口。使用 V1 签名，建议使用 HTTP POST 表单。\n")
	} else if doc.Service == "VOD" {
		b.WriteString("- 本页列出已生成 SDK 的点播接口。支持 HTTP POST 表单或 GET 查询串，使用 V1 签名。\n")
	} else {
		b.WriteString("- 协议：HTTP POST（表单参数）或 GET（查询串），V1 签名；对象与数组参数可写成扁平字段（`Input.Bucket`、`Outputs.1.OutputObject`）或 JSON 字符串\n")
		b.WriteString("- 时间：`yyyy-MM-ddTHH:mm:ssZ`（UTC）；资源 ID 是字符串，`PipelineId` 与模板 ID 入参同时接受数字\n")
	}
	if doc.Service == "Admin" {
		b.WriteString("- 使用平台管理员密钥签名。管理用户密钥时须指定 `UserId`。\n\n")
	} else {
		b.WriteString("- 公共参数包括 `Action`、`Version`、`AccessKeyId`、`Signature`、`SignatureNonce` 和 `Timestamp`。使用用户访问密钥签名，请求在该用户账号下执行。\n\n")
	}

	byTag := map[string][]Action{}
	for _, a := range doc.Actions {
		tag := tagOf(a.Name)
		byTag[tag] = append(byTag[tag], a)
	}
	tags := make([]string, 0, len(byTag))
	for tag := range byTag {
		tags = append(tags, tag)
	}
	sort.Strings(tags)

	b.WriteString("## 动作\n\n")
	for _, tag := range tags {
		fmt.Fprintf(&b, "### %s\n\n", tag)
		for _, a := range byTag[tag] {
			fmt.Fprintf(&b, "#### %s\n\n%s\n\n", a.Name, a.Doc)
			fmt.Fprintf(&b, "身份：%s\n\n", authText(a.Auth))
			if len(a.Request) == 0 {
				b.WriteString("无参数。\n\n")
			} else {
				b.WriteString("| 参数 | 类型 | 必填 | 说明 |\n|---|---|---|---|\n")
				for _, r := range doc.Rows(a.Request) {
					fmt.Fprintf(&b, "| `%s` | %s | %s | %s |\n", r.Name, cell(doc.Describe(r.Type, 0), ""), yesNo(r.Required), cell(r.Doc, r.Wire))
				}
				b.WriteString("\n")
			}
			b.WriteString("| 返回字段 | 类型 | 说明 |\n|---|---|---|\n")
			fmt.Fprintf(&b, "| `RequestId` | string | 请求 ID，同时在 `X-Request-Id` 响应头里 |\n")
			for _, f := range a.Response {
				fmt.Fprintf(&b, "| `%s` | %s | %s |\n", f.Name, cell(doc.Describe(f.Type, 0), ""), cell(f.Doc, ""))
			}
			b.WriteString("\n")
		}
	}

	b.WriteString("## 类型\n\n")
	for _, name := range doc.SortedTypes() {
		t := doc.Types[name]
		fmt.Fprintf(&b, "### %s\n\n", names.Type(name))
		if len(t.Fields) == 0 {
			b.WriteString("无字段。\n\n")
			continue
		}
		b.WriteString("| 字段 | 类型 | 必填 | 说明 |\n|---|---|---|---|\n")
		for _, f := range t.Fields {
			fmt.Fprintf(&b, "| `%s` | %s | %s | %s |\n", f.Name, cell(doc.Describe(f.Type, 0), ""), yesNo(f.Required), cell(f.Doc, ""))
		}
		b.WriteString("\n")
	}
	return []byte(strings.TrimSuffix(b.String(), "\n"))
}

func authText(level string) string {
	switch level {
	case "none":
		return "无需签名"
	case "user":
		return "用户"
	case "service":
		return "服务账号 / 平台管理员"
	case "root":
		return "平台管理员"
	}
	return level
}

func yesNo(b bool) string {
	if b {
		return "是"
	}
	return "否"
}

// cell renders a doc comment for a table cell, with the wire note of
// indexed list parameters.
func cell(doc, wire string) string {
	if wire == "indexed" {
		doc = strings.TrimSpace(doc + " 以 `Name.1`、`Name.2` … 或一个逗号分隔的值传入。")
	}
	return strings.ReplaceAll(doc, "|", "\\|")
}
