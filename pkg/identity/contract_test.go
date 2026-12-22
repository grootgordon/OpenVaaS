package identity

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/grootgordon/OpenVaaS/pkg/contract"
	"github.com/grootgordon/OpenVaaS/pkg/openapi"
)

func TestIdentityArtifacts(t *testing.T) {
	root, err := contract.ModuleRoot(".")
	if err != nil {
		t.Fatal(err)
	}
	docs, err := contract.LoadDocs(root, "pkg/identity")
	if err != nil {
		t.Fatal(err)
	}
	srv := openapi.NewServer("Identity", AdminVersion, nil)
	RegisterAdminActions(srv, nil, nil)
	full, public := contract.Build(srv, docs), contract.BuildPublic(srv, docs)
	if len(full.Actions) != 9 || len(public.Actions) != 4 {
		t.Fatal("incomplete identity contract")
	}
	for _, a := range public.Actions {
		if !strings.Contains(a.Name, "AccessKey") {
			t.Fatalf("unexpected self-service action %s", a.Name)
		}
		for _, f := range a.Request {
			if f.Name == "UserId" || f.Name == "TenantId" {
				t.Fatalf("explicit user scope on %s", a.Name)
			}
		}
	}
	check := func(path string, want []byte) {
		t.Helper()
		got, err := os.ReadFile(filepath.Join(root, path))
		if err != nil || !bytes.Equal(got, want) {
			t.Errorf("run make gen to regenerate %s", path)
		}
	}
	raw, err := contract.Snapshot(full)
	if err != nil {
		t.Fatal(err)
	}
	check("docs/contract/identity.json", raw)
	admin := contract.BuildIdentityAdmin(srv, docs)
	for _, doc := range []*contract.Document{admin, public} {
		name := strings.ToLower(doc.Service)
		raw, err := contract.OpenAPI(doc)
		if err != nil {
			t.Fatal(err)
		}
		check("docs/openapi/"+name+".openapi.json", raw)
		check("docs/api/API-"+doc.Service+"-REFERENCE.md", contract.Markdown(doc))
		types, actions, err := contract.GoSDK(doc)
		if err != nil {
			t.Fatal(err)
		}
		check("sdk/go/"+name+"-types.go", types)
		check("sdk/go/"+name+"-actions.go", actions)
		check("sdk/python/openvaas/"+name+".py", contract.PythonSDK(doc))
		for path, contents := range contract.JavaSDK(doc) {
			check("sdk/java/src/main/java/"+path, contents)
		}
		check("sdk/typescript/src/"+name+"-types.ts", contract.TypeScript(doc))
		check("sdk/typescript/src/"+name+".ts", contract.TypeScriptSDK(doc))
	}
}
