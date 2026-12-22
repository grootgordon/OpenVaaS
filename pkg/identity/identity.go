// Package identity implements the multi-tenant user and access key model
// shared by the MPS and VOD control planes (the equivalent of Alibaba Cloud
// RAM users and access keys). Both services point at the same identity
// database: a standalone one when identity.database is configured, or the
// service's own database otherwise. Tables use neutral names because the
// database may hold only identity data.
package identity

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/grootgordon/OpenVaaS/pkg/db"
	"github.com/grootgordon/OpenVaaS/pkg/idgen"
	"github.com/grootgordon/OpenVaaS/pkg/openapi"
	"github.com/grootgordon/OpenVaaS/pkg/secret"
)

//go:embed migrations/*.sql
var migrationFS embed.FS

//go:embed migrations-mysql/*.sql
var mysqlMigrationFS embed.FS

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

// Access key scopes.
const (
	ScopeFull     = "full"
	ScopeReadonly = "readonly"
)

// AccessKey is a credential pair belonging to a tenant.
type AccessKey struct {
	ID              int64
	TenantID        int64
	AccessKeyID     string
	AccessKeySecret string // only populated when the key is created
	Status          string
	// Name is a note about the key's purpose.
	Name string
	// Scope is full or readonly (DESIGN-PLATFORM.md 4.2).
	Scope     string
	CreatedAt time.Time
	// LastUsedAt is when the key last authenticated a request.
	LastUsedAt *time.Time
}

// Store persists tenants and access keys.
type Store struct {
	db     *sql.DB
	box    *secret.Box
	rootAK string
	rootSK string
	rootID int64

	mu      sync.Mutex
	touched map[string]int64 // access key id -> last time last_used_at was written
}

// lastUsedInterval is how often the last use of a key is written: every
// request would turn each read into a write.
const lastUsedInterval = time.Minute

// NewStore creates a store. rootAK/rootSK are the bootstrap administrator
// credentials taken from configuration (empty disables root access).
func NewStore(d *sql.DB, box *secret.Box, rootAK, rootSK string) *Store {
	return &Store{db: d, box: box, rootAK: rootAK, rootSK: rootSK, rootID: 1, touched: map[string]int64{}}
}

func (s *Store) tenants() string    { return "tenants" }
func (s *Store) accessKeys() string { return "access_keys" }

// Migrate applies the identity migrations for the driver in use.
func (s *Store) Migrate(ctx context.Context) error {
	fsys, dir := migrationFS, "migrations"
	if db.DriverOf(s.db) == db.DriverMySQL {
		fsys, dir = mysqlMigrationFS, "migrations-mysql"
	}
	return db.Migrate(ctx, s.db, fsys, dir)
}

// ---------------------------------------------------------------- tenants

// firstTenantID is the lowest id handed out by allocation: ids look like
// cloud account ids rather than small counters (DESIGN-PLATFORM.md 8.3).
const firstTenantID = 1001

// errTenantIDTaken marks a lost race for an allocated id; the caller retries
// with a fresh view of the table.
var errTenantIDTaken = errors.New("identity: tenant id already taken")

// CreateTenant adds a tenant. An id of 0 allocates the next id, never below
// firstTenantID: via AUTO_INCREMENT on MySQL, via max(id)+1 on SQLite where
// the write lock of the immediate transaction serializes allocators.
//
// The floor matters because bootstrap inserts reserved ids explicitly (the
// service account is 2): without it, the first allocated id would follow
// that row — 3 on SQLite, and on MySQL the counter itself would drop below
// 1001 for good.
func (s *Store) CreateTenant(ctx context.Context, name, role string, id int64) (*Tenant, error) {
	if id < 0 || id == s.rootID {
		return nil, openapi.InvalidParameter("UserId must be 0 for automatic allocation or a positive ID other than %d", s.rootID)
	}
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
	auto := id == 0 && db.DriverOf(s.db) == db.DriverMySQL
	for attempt := 0; ; attempt++ {
		t, err := s.insertTenant(ctx, name, role, id, auto)
		if errors.Is(err, errTenantIDTaken) && attempt < 3 {
			continue
		}
		return t, err
	}
}

// insertTenant is one creation attempt.
func (s *Store) insertTenant(ctx context.Context, name, role string, id int64, auto bool) (*Tenant, error) {
	now := db.Now()
	var t *Tenant
	err := db.InTx(ctx, s.db, func(tx *sql.Tx) error {
		var exists int
		if err := tx.QueryRowContext(ctx, fmt.Sprintf("SELECT COUNT(1) FROM %s WHERE name = ?", s.tenants()), name).Scan(&exists); err != nil {
			return err
		}
		if exists > 0 {
			return openapi.Conflict("EntityAlreadyExists.User", "user %q already exists", name)
		}
		derived := id == 0
		useAutoIncrement := false
		if derived {
			var maxID int64
			if err := tx.QueryRowContext(ctx, fmt.Sprintf("SELECT COALESCE(MAX(id), 0) FROM %s", s.tenants())).Scan(&maxID); err != nil {
				return err
			}
			switch {
			case maxID < firstTenantID:
				id = firstTenantID
			case auto:
				useAutoIncrement = true
			default:
				id = maxID + 1
			}
		}
		var (
			res sql.Result
			err error
		)
		if useAutoIncrement {
			res, err = tx.ExecContext(ctx, fmt.Sprintf(
				"INSERT INTO %s(name, role, status, created_at, updated_at) VALUES(?, ?, ?, ?, ?)", s.tenants()),
				name, role, StatusActive, now, now)
		} else {
			res, err = tx.ExecContext(ctx, fmt.Sprintf(
				"INSERT INTO %s(id, name, role, status, created_at, updated_at) VALUES(?, ?, ?, ?, ?, ?)", s.tenants()),
				id, name, role, StatusActive, now, now)
		}
		if err != nil {
			if !isUnique(err) {
				return err
			}
			switch {
			case useAutoIncrement:
				// The id is unique by construction, so this is the name key:
				// a concurrent request created the same tenant.
				return openapi.Conflict("EntityAlreadyExists.User", "user %q already exists", name)
			case derived:
				// Somebody took the allocated id first.
				return errTenantIDTaken
			default:
				return openapi.Conflict("EntityAlreadyExists.User", "user id %d already exists", id)
			}
		}
		if useAutoIncrement {
			id, err = res.LastInsertId()
			if err != nil {
				return err
			}
		}
		t = &Tenant{ID: id, Name: name, Role: role, Status: StatusActive, CreatedAt: db.Time(now), UpdatedAt: db.Time(now)}
		return nil
	})
	return t, err
}

func isUnique(err error) bool { return db.IsUniqueViolation(err) }

// EnsureTenant returns the tenant with the given name, creating it when it
// does not exist. It is safe to call from every process bootstrapping the
// same shared identity database concurrently: when two processes race, the
// loser of the insert re-reads the winner's row instead of failing startup
// (DESIGN-PLATFORM.md 4.2).
func (s *Store) EnsureTenant(ctx context.Context, name, role string, id int64) (*Tenant, error) {
	if t, err := s.GetTenantByName(ctx, name); err == nil {
		return t, nil
	} else if !openapi.IsCode(err, "EntityNotExists.User") {
		return nil, err
	}
	t, err := s.CreateTenant(ctx, name, role, id)
	if err == nil {
		return t, nil
	}
	if !openapi.IsCode(err, "EntityAlreadyExists.User") {
		return nil, err
	}
	// Lost the race (or the id is taken by another tenant): the name is what
	// identifies the bootstrap tenant, so return the existing row.
	return s.GetTenantByName(ctx, name)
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

// CreateAccessKey generates a new credential pair for a tenant. name is a
// note about the key's purpose; scope is full (default) or readonly.
func (s *Store) CreateAccessKey(ctx context.Context, tenantID int64, name, scope string) (*AccessKey, error) {
	if _, err := s.GetTenant(ctx, tenantID); err != nil {
		return nil, err
	}
	name = strings.TrimSpace(name)
	if scope == "" {
		scope = ScopeFull
	}
	if scope != ScopeFull && scope != ScopeReadonly {
		return nil, openapi.InvalidParameter("Scope must be full or readonly")
	}
	ak := "OV" + idgen.Alnum(22)
	sk := idgen.Alnum(30)
	cipher, err := s.box.Encrypt(sk)
	if err != nil {
		return nil, err
	}
	now := db.Now()
	res, err := s.db.ExecContext(ctx, fmt.Sprintf(
		"INSERT INTO %s(tenant_id, access_key_id, secret_cipher, status, name, scope, created_at) VALUES(?, ?, ?, ?, ?, ?, ?)", s.accessKeys()),
		tenantID, ak, cipher, StatusActive, name, scope, now)
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	return &AccessKey{ID: id, TenantID: tenantID, AccessKeyID: ak, AccessKeySecret: sk, Status: StatusActive,
		Name: name, Scope: scope, CreatedAt: db.Time(now)}, nil
}

// EnsureAccessKey inserts a specific credential pair (bootstrap), or rotates
// the secret when the pair already exists. Safe against concurrent
// bootstrapping: a lost insert race falls back to the update path.
func (s *Store) EnsureAccessKey(ctx context.Context, tenantID int64, ak, sk string) error {
	cipher, err := s.box.Encrypt(sk)
	if err != nil {
		return err
	}
	upsert := func() error {
		res, err := s.db.ExecContext(ctx, fmt.Sprintf(
			"UPDATE %s SET tenant_id = ?, secret_cipher = ?, status = ? WHERE access_key_id = ?", s.accessKeys()),
			tenantID, cipher, StatusActive, ak)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			return nil
		}
		_, err = s.db.ExecContext(ctx, fmt.Sprintf(
			"INSERT INTO %s(tenant_id, access_key_id, secret_cipher, status, created_at) VALUES(?, ?, ?, ?, ?)", s.accessKeys()),
			tenantID, ak, cipher, StatusActive, db.Now())
		return err
	}
	err = upsert()
	if err != nil && isUnique(err) {
		// Another process inserted the key between the UPDATE and the INSERT.
		err = upsert()
	}
	return err
}

// ListAccessKeys returns the keys of a tenant (secrets are never returned).
func (s *Store) ListAccessKeys(ctx context.Context, tenantID int64) ([]AccessKey, error) {
	rows, err := s.db.QueryContext(ctx, fmt.Sprintf(
		"SELECT id, tenant_id, access_key_id, status, name, scope, created_at, last_used_at FROM %s WHERE tenant_id = ? ORDER BY id", s.accessKeys()), tenantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AccessKey
	for rows.Next() {
		var k AccessKey
		var created, lastUsed int64
		if err := rows.Scan(&k.ID, &k.TenantID, &k.AccessKeyID, &k.Status, &k.Name, &k.Scope, &created, &lastUsed); err != nil {
			return nil, err
		}
		k.CreatedAt = db.Time(created)
		if lastUsed > 0 {
			t := db.Time(lastUsed)
			k.LastUsedAt = &t
		}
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

// AccessKeyOwner returns the ID of the account that owns a stored access key.
func (s *Store) AccessKeyOwner(ctx context.Context, accessKeyID string) (int64, error) {
	var id int64
	err := s.db.QueryRowContext(ctx, "SELECT tenant_id FROM "+s.accessKeys()+" WHERE access_key_id = ?", accessKeyID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, openapi.ErrInvalidAccessKeyID()
	}
	return id, err
}

// ValidateDelegatedUser checks that a delegated resource call targets an
// active business user.
func (s *Store) ValidateDelegatedUser(ctx context.Context, userID int64) error {
	if userID == s.rootID {
		return openapi.Forbidden("The requested user is reserved for root")
	}
	t, err := s.GetTenant(ctx, userID)
	if err != nil {
		return err
	}
	if t.Role != RoleUser {
		return openapi.Forbidden("The requested user is not a business account")
	}
	if t.Status != StatusActive {
		return openapi.ErrTenantDisabled()
	}
	return nil
}

// LookupAccessKey implements openapi.Authenticator.
func (s *Store) LookupAccessKey(ctx context.Context, ak string) (openapi.Principal, string, error) {
	if s.rootAK != "" && ak == s.rootAK {
		return openapi.Principal{TenantID: s.rootID, AccessKeyID: ak, Role: openapi.RoleRoot, Name: "root", Status: StatusActive}, s.rootSK, nil
	}
	var tenantID int64
	var cipher, keyStatus, name, role, tenantStatus, scope string
	err := s.db.QueryRowContext(ctx, fmt.Sprintf(
		`SELECT k.tenant_id, k.secret_cipher, k.status, t.name, t.role, t.status, k.scope
		 FROM %s k JOIN %s t ON t.id = k.tenant_id WHERE k.access_key_id = ?`, s.accessKeys(), s.tenants()), ak).
		Scan(&tenantID, &cipher, &keyStatus, &name, &role, &tenantStatus, &scope)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return openapi.Principal{}, "", openapi.ErrInvalidAccessKeyID()
		}
		return openapi.Principal{}, "", err
	}
	if tenantID <= 0 || tenantID == s.rootID {
		return openapi.Principal{}, "", openapi.Forbidden("The access key does not belong to a valid user account")
	}
	sk, err := s.box.Decrypt(cipher)
	if err != nil {
		return openapi.Principal{}, "", err
	}
	status := tenantStatus
	if keyStatus != StatusActive {
		status = StatusDisabled
	}
	if scope == "" {
		scope = ScopeFull
	}
	s.touch(ctx, ak)
	return openapi.Principal{
		TenantID:    tenantID,
		AccessKeyID: ak,
		Role:        openapi.Role(role),
		Name:        name,
		Status:      status,
		Scope:       scope,
	}, sk, nil
}

// touch records that a key was used, at most once a minute per key and
// per process. Failures are ignored: it is bookkeeping, not authentication.
func (s *Store) touch(ctx context.Context, ak string) {
	now := db.Now()
	s.mu.Lock()
	last := s.touched[ak]
	due := now-last >= lastUsedInterval.Milliseconds()
	if due {
		s.touched[ak] = now
	}
	s.mu.Unlock()
	if !due {
		return
	}
	_, _ = s.db.ExecContext(ctx, fmt.Sprintf("UPDATE %s SET last_used_at = ? WHERE access_key_id = ?", s.accessKeys()), now, ak)
}
