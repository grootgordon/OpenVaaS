package mps

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/grootgordon/OpenVaaS/pkg/contract"
	"github.com/grootgordon/OpenVaaS/pkg/openapi"
)

// TestContractSnapshot guards the MPS contract: the typed actions must
// match the committed snapshot (docs/contract/mps.json). Any change to an
// action, a parameter or a response field fails until the snapshot is
// regenerated with `go run ./cmd/openvaas-apidoc -write`.
func TestContractSnapshot(t *testing.T) {
	root, err := contract.ModuleRoot(".")
	if err != nil {
		t.Fatal(err)
	}
	docs, err := contract.LoadDocs(root, "internal/mps", "pkg/ffmpeg", "pkg/openapi")
	if err != nil {
		t.Fatal(err)
	}
	srv := openapi.NewServer("MPS", APIVersion, nil)
	RegisterActions(srv, nil)
	for _, a := range srv.Actions() {
		if a.Request == nil || a.Response == nil {
			t.Errorf("action %s is not typed", a.Name)
		}
	}
	doc := contract.Build(srv, docs)
	got, err := contract.Snapshot(doc)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "docs", "contract", "mps.json")
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (regenerate with `go run ./cmd/openvaas-apidoc -write`)", err)
	}
	if bytes.Equal(got, want) {
		return
	}
	old, err := contract.ParseSnapshot(want)
	if err != nil {
		t.Fatalf("%s is not valid JSON: %v", path, err)
	}
	if changes := contract.Diff(old, doc); len(changes) > 0 {
		t.Fatalf("the MPS contract changed; regenerate with `go run ./cmd/openvaas-apidoc -write`:\n%s",
			strings.Join(changes, "\n"))
	}
	t.Fatalf("the MPS contract snapshot is out of date (documentation text changed); regenerate with `go run ./cmd/openvaas-apidoc -write`")
}
