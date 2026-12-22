// Package identity implements the multi-tenant user and access key model
// shared by the MPS and VOD control planes (the equivalent of Alibaba Cloud
// RAM users and access keys). Each service owns its own tables, prefixed
// with the service name.
package identity

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/grootgordon/OpenVaaS/pkg/db"
	"github.com/grootgordon/OpenVaaS/pkg/idgen"
	"github.com/grootgordon/OpenVaaS/pkg/openapi"
	"github.com/grootgordon/OpenVaaS/pkg/secret"
)

// Status values.
const (
	StatusActive   = "Active"
	StatusDisabled = "Disabled"
)

// Role values.
const (
	RoleUser    = "user"
	RoleService = "service"
)

// Tenant is a user account. Its ID is the UserId exposed by the APIs.
type Tenant struct {
	ID        int64
	Name      string
	Role      string
	Status    string
	CreatedAt time.Time
	UpdatedAt time.Time
}

// AccessKey is a credential pair belonging to a tenant.
type AccessKey struct {
	ID              int64
	TenantID        int64
	AccessKeyID     string
	AccessKeySecret string // only populated when the key is created
	Status          string
	CreatedAt       time.Time
}

// Store persists tenants and access keys.
type Store struct {
	db     *sql.DB
	prefix string
	box    *secret.Box
	rootAK string
	rootSK string
	rootID int64
}

// NewStore creates a store. rootAK/rootSK are the bootstrap administrator
// credentials taken from configuration (empty disables root access).
func NewStore(d *sql.DB, prefix string, box *secret.Box, rootAK, rootSK string) *Store {
	return &Store{db: d, prefix: prefix, box: box, rootAK: rootAK, rootSK: rootSK, rootID: 1}
}

func (s *Store) tenants() string    { return s.prefix + "tenants" }
func (s *Store) accessKeys() string { return s.prefix + "access_keys" }

// Migrate creates the identity tables.
func (s *Store) Migrate(ctx context.Context) error {
	stmt := fmt.Sprintf(`
CREATE TABLE IF NOT EXISTS %s (
	id INTEGER PRIMARY KEY,
	name TEXT NOT NULL UNIQUE,
	role TEXT NOT NULL DEFAULT 'user',
	status TEXT NOT NULL DEFAULT 'Active',
	created_at INTEGER NOT NULL,
	updated_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS %s (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	tenant_id INTEGER NOT NULL,
	access_key_id TEXT NOT NULL UNIQUE,
	secret_cipher TEXT NOT NULL,
	status TEXT NOT NULL DEFAULT 'Active',
	created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_%s_tenant ON %s(tenant_id);
`, s.tenants(), s.accessKeys(), s.accessKeys(), s.accessKeys())
	_, err := s.db.ExecContext(ctx, stmt)
	return err
}

// ---------------------------------------------------------------- tenants

// CreateTenant adds a tenant. An id of 0 allocates the next id (starting at
// 1001, so ids look like cloud account ids rather than small counters).
func (s *Store) CreateTenant(ctx context.Context, name, role string, id int64) (*Tenant, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, openapi.MissingParameter("UserName")
	}
	if role == "" {
		role = RoleUser
	}
	if role != RoleUser && role != RoleService {
		return nil, openapi.InvalidParameter("Role must be user or service")
	}
	now := db.Now()
	var t *Tenant
	err := db.InTx(ctx, s.db, func(tx *sql.Tx) error {
		if id == 0 {
			if err := tx.QueryRowContext(ctx, fmt.Sprintf("SELECT COALESCE(MAX(id), 1000) + 1 FROM %s", s.tenants())).Scan(&id); err != nil {
				return err
			}
		}
		var exists int
		if err := tx.QueryRowContext(ctx, fmt.Sprintf("SELECT COUNT(1) FROM %s WHERE name = ?", s.tenants()), name).Scan(&exists); err != nil {
			return err
		}
		if exists > 0 {
			return openapi.Conflict("EntityAlreadyExists.User", "user %q already exists", name)
		}
		_, err := tx.ExecContext(ctx, fmt.Sprintf(
			"INSERT INTO %s(id, name, role, status, created_at, updated_at) VALUES(?, ?, ?, ?, ?, ?)", s.tenants()),
			id, name, role, StatusActive, now, now)
		if err != nil {
			if isUnique(err) {
				return openapi.Conflict("EntityAlreadyExists.User", "user id %d already exists", id)
			}
			return err
		}
		t = &Tenant{ID: id, Name: name, Role: role, Status: StatusActive, CreatedAt: db.Time(now), UpdatedAt: db.Time(now)}
		return nil
	})
	return t, err
}

func isUnique(err error) bool {
	return err != nil && strings.Contains(strings.ToLower(err.Error()), "unique")
}

// GetTenant loads a tenant by id.
func (s *Store) GetTenant(ctx context.Context, id int64) (*Tenant, error) {
	row := s.db.QueryRowContext(ctx, fmt.Sprintf(
		"SELECT id, name, role, status, created_at, updated_at FROM %s WHERE id = ?", s.tenants()), id)
	return scanTenant(row)
}

// GetTenantByName loads a tenant by name.
func (s *Store) GetTenantByName(ctx context.Context, name string) (*Tenant, error) {
	row := s.db.QueryRowContext(ctx, fmt.Sprintf(
		"SELECT id, name, role, status, created_at, updated_at FROM %s WHERE name = ?", s.tenants()), name)
	return scanTenant(row)
}

type scanner interface {
	Scan(dest ...any) error
}

func scanTenant(row scanner) (*Tenant, error) {
	var t Tenant
	var created, updated int64
	if err := row.Scan(&t.ID, &t.Name, &t.Role, &t.Status, &created, &updated); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, openapi.NotFound("EntityNotExists.User", "user does not exist")
		}
		return nil, err
	}
	t.CreatedAt, t.UpdatedAt = db.Time(created), db.Time(updated)
	return &t, nil
}

// ListTenants returns a page of tenants ordered by id.
func (s *Store) ListTenants(ctx context.Context, pageNo, pageSize int) ([]Tenant, int64, error) {
	if pageNo < 1 {
		pageNo = 1
	}
	if pageSize < 1 || pageSize > 100 {
		pageSize = 20
	}
	var total int64
	if err := s.db.QueryRowContext(ctx, fmt.Sprintf("SELECT COUNT(1) FROM %s", s.tenants())).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.db.QueryContext(ctx, fmt.Sprintf(
		"SELECT id, name, role, status, created_at, updated_at FROM %s ORDER BY id LIMIT ? OFFSET ?", s.tenants()),
		pageSize, (pageNo-1)*pageSize)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []Tenant
	for rows.Next() {
		var t Tenant
		var created, updated int64
		if err := rows.Scan(&t.ID, &t.Name, &t.Role, &t.Status, &created, &updated); err != nil {
			return nil, 0, err
		}
		t.CreatedAt, t.UpdatedAt = db.Time(created), db.Time(updated)
		out = append(out, t)
	}
	return out, total, rows.Err()
}

// UpdateTenant changes a tenant's status and/or name.
func (s *Store) UpdateTenant(ctx context.Context, id int64, status, name string) error {
	if status != "" && status != StatusActive && status != StatusDisabled {
		return openapi.InvalidParameter("Status must be Active or Disabled")
	}
	res, err := s.db.ExecContext(ctx, fmt.Sprintf(
		"UPDATE %s SET status = COALESCE(NULLIF(?, ''), status), name = COALESCE(NULLIF(?, ''), name), updated_at = ? WHERE id = ?", s.tenants()),
		status, name, db.Now(), id)
	if err != nil {
		if isUnique(err) {
			return openapi.Conflict("EntityAlreadyExists.User", "user %q already exists", name)
		}
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return openapi.NotFound("EntityNotExists.User", "user %d does not exist", id)
	}
	return nil
}

// DeleteTenant removes a tenant and all of its access keys.
func (s *Store) DeleteTenant(ctx context.Context, id int64) error {
	return db.InTx(ctx, s.db, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, fmt.Sprintf("DELETE FROM %s WHERE id = ?", s.tenants()), id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return openapi.NotFound("EntityNotExists.User", "user %d does not exist", id)
		}
		_, err = tx.ExecContext(ctx, fmt.Sprintf("DELETE FROM %s WHERE tenant_id = ?", s.accessKeys()), id)
		return err
	})
}

// ---------------------------------------------------------------- access keys

// CreateAccessKey generates a new credential pair for a tenant.
func (s *Store) CreateAccessKey(ctx context.Context, tenantID int64) (*AccessKey, error) {
	if _, err := s.GetTenant(ctx, tenantID); err != nil {
		return nil, err
	}
	ak := "OV" + idgen.Alnum(22)
	sk := idgen.Alnum(30)
	cipher, err := s.box.Encrypt(sk)
	if err != nil {
		return nil, err
	}
	now := db.Now()
	res, err := s.db.ExecContext(ctx, fmt.Sprintf(
		"INSERT INTO %s(tenant_id, access_key_id, secret_cipher, status, created_at) VALUES(?, ?, ?, ?, ?)", s.accessKeys()),
		tenantID, ak, cipher, StatusActive, now)
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	return &AccessKey{ID: id, TenantID: tenantID, AccessKeyID: ak, AccessKeySecret: sk, Status: StatusActive, CreatedAt: db.Time(now)}, nil
}

// EnsureAccessKey inserts a specific credential pair (bootstrap).
func (s *Store) EnsureAccessKey(ctx context.Context, tenantID int64, ak, sk string) error {
	cipher, err := s.box.Encrypt(sk)
	if err != nil {
		return err
	}
	var id int64
	err = s.db.QueryRowContext(ctx, fmt.Sprintf("SELECT id FROM %s WHERE access_key_id = ?", s.accessKeys()), ak).Scan(&id)
	switch {
	case err == nil:
		_, err = s.db.ExecContext(ctx, fmt.Sprintf(
			"UPDATE %s SET tenant_id = ?, secret_cipher = ?, status = ? WHERE id = ?", s.accessKeys()),
			tenantID, cipher, StatusActive, id)
		return err
	case errors.Is(err, sql.ErrNoRows):
		_, err = s.db.ExecContext(ctx, fmt.Sprintf(
			"INSERT INTO %s(tenant_id, access_key_id, secret_cipher, status, created_at) VALUES(?, ?, ?, ?, ?)", s.accessKeys()),
			tenantID, ak, cipher, StatusActive, db.Now())
		return err
	default:
		return err
	}
}

// ListAccessKeys returns the keys of a tenant (secrets are never returned).
func (s *Store) ListAccessKeys(ctx context.Context, tenantID int64) ([]AccessKey, error) {
	rows, err := s.db.QueryContext(ctx, fmt.Sprintf(
		"SELECT id, tenant_id, access_key_id, status, created_at FROM %s WHERE tenant_id = ? ORDER BY id", s.accessKeys()), tenantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AccessKey
	for rows.Next() {
		var k AccessKey
		var created int64
		if err := rows.Scan(&k.ID, &k.TenantID, &k.AccessKeyID, &k.Status, &created); err != nil {
			return nil, err
		}
		k.CreatedAt = db.Time(created)
		out = append(out, k)
	}
	return out, rows.Err()
}

// UpdateAccessKey enables or disables a key.
func (s *Store) UpdateAccessKey(ctx context.Context, tenantID int64, ak, status string) error {
	if status != StatusActive && status != StatusDisabled {
		return openapi.InvalidParameter("Status must be Active or Disabled")
	}
	res, err := s.db.ExecContext(ctx, fmt.Sprintf(
		"UPDATE %s SET status = ? WHERE access_key_id = ? AND tenant_id = ?", s.accessKeys()), status, ak, tenantID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return openapi.NotFound("InvalidAccessKeyId.NotFound", "access key %q does not exist for user %d", ak, tenantID)
	}
	return nil
}

// DeleteAccessKey removes a key.
func (s *Store) DeleteAccessKey(ctx context.Context, tenantID int64, ak string) error {
	res, err := s.db.ExecContext(ctx, fmt.Sprintf(
		"DELETE FROM %s WHERE access_key_id = ? AND tenant_id = ?", s.accessKeys()), ak, tenantID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return openapi.NotFound("InvalidAccessKeyId.NotFound", "access key %q does not exist for user %d", ak, tenantID)
	}
	return nil
}

// ---------------------------------------------------------------- authentication

// LookupAccessKey implements openapi.Authenticator.
func (s *Store) LookupAccessKey(ctx context.Context, ak string) (openapi.Principal, string, error) {
	if s.rootAK != "" && ak == s.rootAK {
		return openapi.Principal{TenantID: s.rootID, AccessKeyID: ak, Role: openapi.RoleRoot, Name: "root", Status: StatusActive}, s.rootSK, nil
	}
	var tenantID int64
	var cipher, keyStatus, name, role, tenantStatus string
	err := s.db.QueryRowContext(ctx, fmt.Sprintf(
		`SELECT k.tenant_id, k.secret_cipher, k.status, t.name, t.role, t.status
		 FROM %s k JOIN %s t ON t.id = k.tenant_id WHERE k.access_key_id = ?`, s.accessKeys(), s.tenants()), ak).
		Scan(&tenantID, &cipher, &keyStatus, &name, &role, &tenantStatus)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return openapi.Principal{}, "", openapi.ErrInvalidAccessKeyID()
		}
		return openapi.Principal{}, "", err
	}
	sk, err := s.box.Decrypt(cipher)
	if err != nil {
		return openapi.Principal{}, "", err
	}
	status := tenantStatus
	if keyStatus != StatusActive {
		status = StatusDisabled
	}
	return openapi.Principal{
		TenantID:    tenantID,
		AccessKeyID: ak,
		Role:        openapi.Role(role),
		Name:        name,
		Status:      status,
	}, sk, nil
}
