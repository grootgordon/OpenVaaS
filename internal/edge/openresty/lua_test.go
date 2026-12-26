package openresty_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/grootgordon/OpenVaaS/internal/edge/edgetest"
)

// TestLuaUnits runs the unit tests of the pure Lua modules (t/) with the
// resty command line of the OpenResty installation that also serves the
// integration tests. They cover the ports of the Go logic (paths, URL
// auth, Referer, playlists, S3 signing, the origin guard) without a
// running nginx, so make test exercises them wherever it can run the
// data plane.
func TestLuaUnits(t *testing.T) {
	bin := edgetest.FindOpenResty(t)
	resty := filepath.Join(filepath.Dir(bin), "resty")
	if _, err := os.Stat(resty); err != nil {
		found, lookupErr := exec.LookPath("resty")
		if lookupErr != nil {
			t.Skipf("resty not found next to %s or on PATH: %v", bin, lookupErr)
		}
		resty = found
	}
	cmd := exec.Command("/bin/sh", "./run.sh")
	cmd.Dir = "t"
	cmd.Env = append(os.Environ(), "OPENRESTY_RESTY="+resty)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("Lua unit tests failed: %v\n%s", err, out)
	}
	t.Logf("%s", out)
}
