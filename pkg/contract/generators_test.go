package contract_test

import (
	"encoding/json"
	"regexp"
	"strings"
	"testing"

	"github.com/grootgordon/OpenVaaS/internal/mps"
	"github.com/grootgordon/OpenVaaS/pkg/contract"
	"github.com/grootgordon/OpenVaaS/pkg/openapi"
)

func build(t *testing.T) (*openapi.Server, *contract.Docs) {
	t.Helper()
	root, err := contract.ModuleRoot(".")
	if err != nil {
		t.Fatal(err)
	}
	docs, err := contract.LoadDocs(root, "internal/mps", "pkg/ffmpeg", "pkg/openapi")
	if err != nil {
		t.Fatal(err)
	}
	srv := openapi.NewServer("MPS", mps.APIVersion, nil)
	mps.RegisterActions(srv, nil)
	return srv, docs
}

func buildPublic(t *testing.T) *contract.Document {
	t.Helper()
	srv, docs := build(t)
	doc := contract.BuildPublic(srv, docs)
	if len(doc.Actions) == 0 {
		t.Fatal("no typed actions")
	}
	return doc
}

func TestPublicContract(t *testing.T) {
	srv, docs := build(t)
	full := contract.Build(srv, docs)
	public := contract.BuildPublic(srv, docs)
	if action, ok := full.Action("CreateBucket"); !ok || action.Auth != "service" {
		t.Fatal("full contract lacks the service-only CreateBucket action")
	}
	for _, action := range full.Actions {
		_, publicAction := public.Action(action.Name)
		if publicAction != (action.Auth == "user") {
			t.Errorf("public visibility of %s does not match its %s auth level", action.Name, action.Auth)
		}
	}
	job := public.Types["mps.Job"]
	for _, field := range job.Fields {
		if field.Name == "UserId" {
			return
		}
	}
	t.Error("public Job type lacks UserId")
}

func TestOpenAPI(t *testing.T) {
	doc := buildPublic(t)
	raw, err := contract.OpenAPI(doc)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), `"TenantId"`) {
		t.Error("public OpenAPI advertises TenantId")
	}
	var out struct {
		OpenAPI string `json:"openapi"`
		Paths   map[string]struct {
			Post struct {
				OperationID string `json:"operationId"`
				Responses   map[string]json.RawMessage
			} `json:"post"`
		} `json:"paths"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("the document is not valid JSON: %v", err)
	}
	if out.OpenAPI != "3.0.3" || len(out.Paths) != len(doc.Actions) {
		t.Fatalf("openapi %s with %d paths for %d actions", out.OpenAPI, len(out.Paths), len(doc.Actions))
	}
	for _, a := range doc.Actions {
		p, ok := out.Paths["/"+a.Name]
		if !ok || p.Post.OperationID != a.Name || len(p.Post.Responses) != 2 {
			t.Errorf("action %s: %+v", a.Name, p)
		}
	}
}

func TestMarkdown(t *testing.T) {
	doc := buildPublic(t)
	md := string(contract.Markdown(doc))
	for _, a := range doc.Actions {
		if !strings.Contains(md, "#### "+a.Name+"\n") {
			t.Errorf("no section for %s", a.Name)
		}
	}
	for _, want := range []string{"| `Input.Bucket` |", "| `Outputs` |", "| `JobIds` |", "以 `Name.1`、`Name.2`"} {
		if !strings.Contains(md, want) {
			t.Errorf("reference lacks %q", want)
		}
	}
	if !strings.Contains(md, "### Job\n") {
		t.Error("reference lacks the Job type")
	}
	if strings.Contains(md, "TenantId") || strings.Contains(md, "服务账号") {
		t.Error("public reference advertises service-account delegation")
	}
}

func TestTypeScript(t *testing.T) {
	doc := buildPublic(t)
	ts := string(contract.TypeScript(doc))
	declared := map[string]int{}
	for _, m := range regexp.MustCompile(`(?m)^export interface (\w+) \{`).FindAllStringSubmatch(ts, -1) {
		declared[m[1]]++
	}
	for name, n := range declared {
		if n > 1 {
			t.Errorf("interface %s declared %d times", name, n)
		}
	}
	for _, a := range doc.Actions {
		for _, suffix := range []string{"Request", "Response"} {
			if declared[a.Name+suffix] == 0 {
				t.Errorf("interface %s%s missing", a.Name, suffix)
			}
		}
		if !strings.Contains(ts, "  "+a.Name+": { request: "+a.Name+"Request; response: "+a.Name+"Response };") {
			t.Errorf("Actions lacks %s", a.Name)
		}
	}
	for _, name := range doc.SortedTypes() {
		if declared[doc.Names().Type(name)] == 0 {
			t.Errorf("type %s (%s) missing", name, doc.Names().Type(name))
		}
	}
	// Optional request fields are optional; required ones are not.
	if !strings.Contains(ts, "  OutputBucket?: string;") || !strings.Contains(ts, "  Input: Input;") {
		t.Error("SubmitJobsRequest: required / optional markers are wrong")
	}
}
