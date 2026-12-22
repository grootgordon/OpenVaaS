package identity

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/grootgordon/OpenVaaS/internal/testenv"
	"github.com/grootgordon/OpenVaaS/pkg/db"
	"github.com/grootgordon/OpenVaaS/pkg/openapi"
	"github.com/grootgordon/OpenVaaS/pkg/secret"
)

func newTestStore(t *testing.T) *Store {
	t.Helper()
	d, err := db.Open(testenv.Database(t, filepath.Join(t.TempDir(), "id.db")))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	box, err := secret.NewBox("")
	if err != nil {
		t.Fatal(err)
	}
	st := NewStore(d, box, "root-ak", "root-sk")
	if err := st.Migrate(context.Background()); err != nil {
		t.Fatal(err)
	}
	return st
}

func TestTenantLifecycle(t *testing.T) {
	ctx := context.Background()
	st := newTestStore(t)

	a, err := st.CreateTenant(ctx, "alice", RoleUser, 0)
	if err != nil || a.ID != 1001 || a.Status != StatusActive {
		t.Fatalf("CreateTenant = %+v, %v", a, err)
	}
	b, _ := st.CreateTenant(ctx, "bob", RoleService, 0)
	if b.ID != 1002 || b.Role != RoleService {
		t.Fatalf("second tenant = %+v", b)
	}
	if c, err := st.CreateTenant(ctx, "carol", RoleUser, 5000); err != nil || c.ID != 5000 {
		t.Fatalf("explicit id = %+v, %v", c, err)
	}
	if _, err := st.CreateTenant(ctx, "alice", RoleUser, 0); !openapi.IsCode(err, "EntityAlreadyExists.User") {
		t.Errorf("duplicate name = %v", err)
	}
	if _, err := st.CreateTenant(ctx, "dave", RoleUser, 5000); !openapi.IsCode(err, "EntityAlreadyExists.User") {
		t.Errorf("duplicate id = %v", err)
	}
	if _, err := st.CreateTenant(ctx, "eve", "superuser", 0); !openapi.IsCode(err, "InvalidParameter") {
		t.Errorf("bad role = %v", err)
	}

	got, err := st.GetTenantByName(ctx, "alice")
	if err != nil || got.ID != a.ID {
		t.Fatalf("GetTenantByName = %+v, %v", got, err)
	}
	if _, err := st.GetTenant(ctx, 9999); !openapi.IsCode(err, "EntityNotExists.User") {
		t.Errorf("missing tenant = %v", err)
	}
	tenants, total, err := st.ListTenants(ctx, 1, 2)
	if err != nil || total != 3 || len(tenants) != 2 || tenants[0].Name != "alice" {
		t.Errorf("ListTenants = %d/%d %v, %v", len(tenants), total, tenants, err)
	}

	if err := st.UpdateTenant(ctx, a.ID, StatusDisabled, ""); err != nil {
		t.Fatal(err)
	}
	if got, _ := st.GetTenant(ctx, a.ID); got.Status != StatusDisabled || got.Name != "alice" {
		t.Errorf("after disable = %+v", got)
	}
	if err := st.UpdateTenant(ctx, a.ID, "Weird", ""); !openapi.IsCode(err, "InvalidParameter") {
		t.Errorf("bad status = %v", err)
	}
	if err := st.UpdateTenant(ctx, 9999, StatusActive, ""); !openapi.IsCode(err, "EntityNotExists.User") {
		t.Errorf("update missing = %v", err)
	}
}

func TestAccessKeys(t *testing.T) {
	ctx := context.Background()
	st := newTestStore(t)
	tenant, _ := st.CreateTenant(ctx, "alice", RoleUser, 0)

	key, err := st.CreateAccessKey(ctx, tenant.ID, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(key.AccessKeyID, "OV") || len(key.AccessKeyID) != 24 || len(key.AccessKeySecret) != 30 {
		t.Fatalf("unexpected key %+v", key)
	}
	p, sk, err := st.LookupAccessKey(ctx, key.AccessKeyID)
	if err != nil || sk != key.AccessKeySecret || p.TenantID != tenant.ID || p.Role != openapi.RoleUser || p.Name != "alice" || p.Status != StatusActive {
		t.Fatalf("LookupAccessKey = %+v, %q, %v", p, sk, err)
	}
	if _, _, err := st.LookupAccessKey(ctx, "OVunknown"); !openapi.IsCode(err, "InvalidAccessKeyId.NotFound") {
		t.Errorf("unknown key = %v", err)
	}
	root, rootSK, err := st.LookupAccessKey(ctx, "root-ak")
	if err != nil || root.Role != openapi.RoleRoot || rootSK != "root-sk" {
		t.Errorf("root lookup = %+v, %q, %v", root, rootSK, err)
	}

	// Listing never exposes secrets.
	keys, _ := st.ListAccessKeys(ctx, tenant.ID)
	if len(keys) != 1 || keys[0].AccessKeySecret != "" {
		t.Errorf("ListAccessKeys = %+v", keys)
	}

	// A disabled key authenticates as disabled.
	if err := st.UpdateAccessKey(ctx, tenant.ID, key.AccessKeyID, StatusDisabled); err != nil {
		t.Fatal(err)
	}
	if p, _, _ := st.LookupAccessKey(ctx, key.AccessKeyID); p.Status != StatusDisabled {
		t.Errorf("disabled key status = %q", p.Status)
	}
	// Keys of another tenant cannot be touched.
	other, _ := st.CreateTenant(ctx, "bob", RoleUser, 0)
	if err := st.UpdateAccessKey(ctx, other.ID, key.AccessKeyID, StatusActive); !openapi.IsCode(err, "InvalidAccessKeyId.NotFound") {
		t.Errorf("cross-tenant update = %v", err)
	}
	if err := st.DeleteAccessKey(ctx, other.ID, key.AccessKeyID); !openapi.IsCode(err, "InvalidAccessKeyId.NotFound") {
		t.Errorf("cross-tenant delete = %v", err)
	}

	// Bootstrap keys are idempotent and can be rotated.
	if err := st.EnsureAccessKey(ctx, tenant.ID, "fixed-ak", "fixed-sk"); err != nil {
		t.Fatal(err)
	}
	if err := st.EnsureAccessKey(ctx, tenant.ID, "fixed-ak", "rotated-sk"); err != nil {
		t.Fatal(err)
	}
	if _, sk, _ := st.LookupAccessKey(ctx, "fixed-ak"); sk != "rotated-sk" {
		t.Errorf("rotated secret = %q", sk)
	}
	if keys, _ := st.ListAccessKeys(ctx, tenant.ID); len(keys) != 2 {
		t.Errorf("expected 2 keys, got %d", len(keys))
	}

	if err := st.EnsureAccessKey(ctx, other.ID, "fixed-ak", "different-secret"); !openapi.IsCode(err, "EntityAlreadyExists.AccessKey") {
		t.Fatalf("bootstrap reassignment = %v", err)
	}
	if p, secret, err := st.LookupAccessKey(ctx, "fixed-ak"); err != nil || p.TenantID != tenant.ID || secret != "rotated-sk" {
		t.Fatal("bootstrap collision changed the original credential")
	}
	if err := st.EnsureAccessKey(ctx, other.ID, "root-ak", "different-secret"); !openapi.IsCode(err, "InvalidParameter") {
		t.Fatalf("root collision = %v", err)
	}
	if err := st.UpdateAccessKey(ctx, tenant.ID, "fixed-ak", StatusDisabled); err != nil {
		t.Fatal(err)
	}
	if err := st.EnsureAccessKey(ctx, tenant.ID, "fixed-ak", "changed-after-restart"); err != nil {
		t.Fatal(err)
	}
	if p, _, err := st.LookupAccessKey(ctx, "fixed-ak"); err != nil || p.Status != StatusDisabled {
		t.Fatal("bootstrap re-enabled a disabled key")
	}

	// Deleting a tenant removes its keys.
	if err := st.DeleteTenant(ctx, tenant.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.LookupAccessKey(ctx, "fixed-ak"); !openapi.IsCode(err, "InvalidAccessKeyId.NotFound") {
		t.Errorf("key after tenant delete = %v", err)
	}
}

// TestTenantIDFloor pins the allocation rule shared by both dialects:
// allocated ids never drop below 1001, even when bootstrap inserted a
// reserved id first (the service account is 2).
func TestTenantIDFloor(t *testing.T) {
	ctx := context.Background()
	st := newTestStore(t)

	if _, err := st.CreateTenant(ctx, "vod-service", RoleService, 2); err != nil {
		t.Fatal(err)
	}
	a, err := st.CreateTenant(ctx, "alice", RoleUser, 0)
	if err != nil || a.ID != 1001 {
		t.Fatalf("first allocated id = %d, %v; want 1001", a.ID, err)
	}
	b, err := st.CreateTenant(ctx, "bob", RoleUser, 0)
	if err != nil || b.ID != 1002 {
		t.Fatalf("second allocated id = %d, %v; want 1002", b.ID, err)
	}
	if c, err := st.CreateTenant(ctx, "carol", RoleUser, 5000); err != nil || c.ID != 5000 {
		t.Fatalf("explicit id = %+v, %v", c, err)
	}
	if d, err := st.CreateTenant(ctx, "dave", RoleUser, 0); err != nil || d.ID != 5001 {
		t.Fatalf("allocated id after an explicit one = %+v, %v; want 5001", d, err)
	}
	// An upgrade can restore historical IDs independently of live accounts.
	if _, err := st.db.ExecContext(ctx, "INSERT INTO tenant_ids(id) VALUES(?)", 7000); err != nil {
		t.Fatal(err)
	}
	if e, err := st.CreateTenant(ctx, "eve", RoleUser, 0); err != nil || e.ID != 7001 {
		t.Fatalf("allocation after restored reservation: %+v %v", e, err)
	}
}

// TestSharedIdentityDatabase covers the M1 requirement that MPS and VOD
// point at one identity database: two Store instances (two services) on the
// same file see each other's tenants, and concurrent bootstrapping of the
// same demo tenant converges instead of failing (G-01, G-36).
func TestSharedIdentityDatabase(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "identity.db")
	box, _ := secret.NewBox("")

	newStore := func() *Store {
		t.Helper()
		d, err := db.Open(db.Config{Path: path})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { d.Close() })
		st := NewStore(d, box, "", "")
		if err := st.Migrate(ctx); err != nil {
			t.Fatal(err)
		}
		return st
	}
	mps := newStore()
	vod := newStore()

	// A tenant created through one store resolves through the other.
	if _, err := mps.EnsureTenant(ctx, "demo", RoleUser, 1001); err != nil {
		t.Fatal(err)
	}
	demo, err := vod.GetTenantByName(ctx, "demo")
	if err != nil || demo.ID != 1001 {
		t.Fatalf("vod sees mps tenant: %+v, %v", demo, err)
	}

	// Concurrent bootstrapping of the same tenant and key converges.
	const n = 8
	errCh := make(chan error, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			d, err := db.Open(db.Config{Path: path})
			if err != nil {
				errCh <- err
				return
			}
			defer d.Close()
			st := NewStore(d, box, "", "")
			if err := st.Migrate(ctx); err != nil {
				errCh <- err
				return
			}
			tt, err := st.EnsureTenant(ctx, "demo", RoleUser, 1001)
			if err != nil {
				errCh <- err
				return
			}
			if err := st.EnsureAccessKey(ctx, tt.ID, "openvaas-demo", "demo-secret"); err != nil {
				errCh <- err
				return
			}
		}()
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Errorf("concurrent bootstrap: %v", err)
	}

	tenants, total, err := vod.ListTenants(ctx, 1, 100)
	if err != nil || total != 1 || len(tenants) != 1 {
		t.Fatalf("exactly one tenant after concurrent bootstrap: %d/%d %v %v", len(tenants), total, tenants, err)
	}
	p, sk, err := vod.LookupAccessKey(ctx, "openvaas-demo")
	if err != nil || sk != "demo-secret" || p.TenantID != 1001 {
		t.Fatalf("LookupAccessKey = %+v, %q, %v", p, sk, err)
	}
}

func TestSecretsAreEncryptedAtRest(t *testing.T) {
	ctx := context.Background()
	d, err := db.Open(testenv.Database(t, filepath.Join(t.TempDir(), "id.db")))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	key := "MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=" // 32 bytes
	box, err := secret.NewBox(key)
	if err != nil {
		t.Fatal(err)
	}
	st := NewStore(d, box, "", "")
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	tenant, _ := st.CreateTenant(ctx, "alice", RoleUser, 0)
	ak, _ := st.CreateAccessKey(ctx, tenant.ID, "", "")
	var cipher string
	if err := d.QueryRowContext(ctx, `SELECT secret_cipher FROM access_keys WHERE access_key_id = ?`, ak.AccessKeyID).Scan(&cipher); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(cipher, ak.AccessKeySecret) || !strings.HasPrefix(cipher, "v1:") {
		t.Fatalf("secret is not encrypted at rest: %q", cipher)
	}
	if _, sk, err := st.LookupAccessKey(ctx, ak.AccessKeyID); err != nil || sk != ak.AccessKeySecret {
		t.Errorf("LookupAccessKey = %q, %v", sk, err)
	}
}

// TestAccessKeyAttributes covers the name, the scope and the last use
// time of an access key (G-02).
func TestAccessKeyAttributes(t *testing.T) {
	ctx := context.Background()
	st := newTestStore(t)
	tenant, _ := st.CreateTenant(ctx, "alice", RoleUser, 0)

	key, err := st.CreateAccessKey(ctx, tenant.ID, "reconciliation script", ScopeReadonly)
	if err != nil {
		t.Fatal(err)
	}
	if key.Name != "reconciliation script" || key.Scope != ScopeReadonly || key.AccessKeySecret == "" {
		t.Fatalf("created key = %+v", key)
	}
	if _, err := st.CreateAccessKey(ctx, tenant.ID, "x", "admin"); !openapi.IsCode(err, "InvalidParameter") {
		t.Errorf("unknown scope = %v", err)
	}
	full, err := st.CreateAccessKey(ctx, tenant.ID, "", "")
	if err != nil || full.Scope != ScopeFull {
		t.Fatalf("default scope = %+v, %v", full, err)
	}

	// The scope reaches the principal; root is always full.
	p, _, err := st.LookupAccessKey(ctx, key.AccessKeyID)
	if err != nil || p.Scope != ScopeReadonly {
		t.Fatalf("principal = %+v, %v", p, err)
	}
	if root, _, _ := st.LookupAccessKey(ctx, "root-ak"); root.Scope != "" && root.Scope != ScopeFull {
		t.Errorf("root scope = %q", root.Scope)
	}

	// The last use is recorded (at most once a minute per key, so the
	// first lookup writes it).
	keys, err := st.ListAccessKeys(ctx, tenant.ID)
	if err != nil || len(keys) != 2 {
		t.Fatalf("ListAccessKeys = %+v, %v", keys, err)
	}
	if keys[0].LastUsedAt == nil {
		t.Error("LastUsedAt must be set after the key was used")
	}
	if keys[0].Name != "reconciliation script" || keys[0].Scope != ScopeReadonly || keys[0].AccessKeySecret != "" {
		t.Errorf("listed key = %+v", keys[0])
	}
	if keys[1].LastUsedAt != nil {
		t.Error("an unused key must have no LastUsedAt")
	}
}

func TestRetiredTenantID(t *testing.T) {
	ctx := context.Background()
	st := newTestStore(t)
	old, err := st.CreateTenant(ctx, "original", RoleUser, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err = st.DeleteTenant(ctx, old.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = st.CreateTenant(ctx, "different", RoleUser, old.ID); !openapi.IsCode(err, "EntityAlreadyExists.User") {
		t.Fatalf("retired id was accepted: %v", err)
	}
	next, err := st.CreateTenant(ctx, "original", RoleUser, 0)
	if err != nil || next.ID <= old.ID {
		t.Fatalf("automatic allocation: %+v %v", next, err)
	}
	if _, err = st.GetTenant(ctx, old.ID); !openapi.IsCode(err, "EntityNotExists.User") {
		t.Fatalf("old tenant: %v", err)
	}
}
