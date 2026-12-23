package vod

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/grootgordon/OpenVaaS/pkg/audit"
	"github.com/grootgordon/OpenVaaS/pkg/contract"
	"github.com/grootgordon/OpenVaaS/pkg/openapi"
)

func TestVODPublicContract(t *testing.T) {
	root, err := contract.ModuleRoot(".")
	if err != nil {
		t.Fatal(err)
	}
	docs, err := contract.LoadDocs(root, "internal/vod", "pkg/ffmpeg", "pkg/openapi", "pkg/audit")
	if err != nil {
		t.Fatal(err)
	}
	srv := openapi.NewServer("VOD", APIVersion, nil)
	RegisterActions(srv, nil)
	audit.RegisterActions(srv, nil)
	doc := contract.BuildPublic(srv, docs)
	for _, registered := range srv.Actions() {
		action := registered.Name
		if _, ok := doc.Action(action); !ok {
			t.Errorf("missing VOD SDK method %s", action)
		}
	}
	for _, a := range doc.Actions {
		for _, f := range a.Request {
			if f.Name == "TenantId" || f.Name == "UserId" {
				t.Errorf("%s exposes %s", a.Name, f.Name)
			}
		}
	}
	check := func(path string, want []byte) {
		t.Helper()
		got, err := os.ReadFile(filepath.Join(root, path))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("%s needs regeneration with make gen", path)
		}
	}
	snapshot, err := contract.Snapshot(contract.Build(srv, docs))
	if err != nil {
		t.Fatal(err)
	}
	check("docs/contract/vod.json", snapshot)
	api, err := contract.OpenAPI(doc)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(api, []byte("TenantId")) || !bytes.Contains(api, []byte("https://vod.example.com")) {
		t.Error("unexpected VOD public parameters or endpoint")
	}
	check("docs/openapi/vod.openapi.json", api)
	check("docs/api/API-VOD-REFERENCE.md", contract.Markdown(doc))
	types, actions, err := contract.GoSDK(doc)
	if err != nil {
		t.Fatal(err)
	}
	check("sdk/go/vod-types.go", types)
	check("sdk/go/vod-actions.go", actions)
	check("sdk/typescript/src/vod-types.ts", contract.TypeScript(doc))
	check("sdk/typescript/src/vod.ts", contract.TypeScriptSDK(doc))
	check("sdk/python/openvaas/vod.py", contract.PythonSDK(doc))
	for path, content := range contract.JavaSDK(doc) {
		check("sdk/java/src/main/java/"+path, content)
	}
}
