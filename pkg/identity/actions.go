package identity

import (
	"context"
	"time"

	"github.com/grootgordon/OpenVaaS/pkg/openapi"
)

// AdminVersion is the API version of the user / access key actions.
const AdminVersion = "2015-05-01"

// UserDTO is the API representation of a tenant.
type UserDTO struct {
	UserID     int64     `json:"UserId"`
	UserName   string    `json:"UserName"`
	Role       string    `json:"Role"`
	Status     string    `json:"Status"`
	CreateTime time.Time `json:"CreateTime"`
	UpdateTime time.Time `json:"UpdateTime"`
}

// AccessKeyDTO is the API representation of an access key. The secret is
// only present in the response that creates the key.
type AccessKeyDTO struct {
	AccessKeyID     string `json:"AccessKeyId"`
	AccessKeySecret string `json:"AccessKeySecret,omitempty"`
	Status          string `json:"Status"`
	// Name is the note about the key's purpose.
	Name string `json:"Name,omitempty"`
	// Scope is full or readonly.
	Scope string `json:"Scope"`
	// LastUsedTime is when the key last authenticated a request.
	LastUsedTime *time.Time `json:"LastUsedTime,omitempty"`
	CreateTime   time.Time  `json:"CreateTime"`
	UserID       int64      `json:"UserId"`
}

func toUserDTO(t *Tenant) UserDTO {
	return UserDTO{UserID: t.ID, UserName: t.Name, Role: t.Role, Status: t.Status, CreateTime: t.CreatedAt, UpdateTime: t.UpdatedAt}
}

func toKeyDTO(k *AccessKey) AccessKeyDTO {
	scope := k.Scope
	if scope == "" {
		scope = ScopeFull
	}
	return AccessKeyDTO{AccessKeyID: k.AccessKeyID, AccessKeySecret: k.AccessKeySecret, Status: k.Status,
		Name: k.Name, Scope: scope, LastUsedTime: k.LastUsedAt, CreateTime: k.CreatedAt, UserID: k.TenantID}
}

// RegisterAdminActions registers the RAM style user and access key actions.
// onCreateUser, when non-nil, is called right after a user is created (for
// example to provision resources). A failure is reported as a warning: the
// user exists either way and provisioning can be retried lazily.
func RegisterAdminActions(srv *openapi.Server, st *Store, onCreateUser func(ctx context.Context, t *Tenant) error) {
	reg := func(name string, level openapi.AuthLevel, doc string, h openapi.Handler) {
		srv.RegisterVersioned(name, AdminVersion, level, doc, h)
	}

	reg("CreateUser", openapi.AuthRoot, "Creates a user (tenant) together with its first access key.", func(ctx context.Context, req *openapi.Request) (any, error) {
		var in struct {
			UserName string `json:"UserName" validate:"required"`
			Role     string `json:"Role"`
			UserID   int64  `json:"UserId"`
		}
		if err := req.Bind(&in); err != nil {
			return nil, err
		}
		t, err := st.CreateTenant(ctx, in.UserName, in.Role, in.UserID)
		if err != nil {
			return nil, err
		}
		key, err := st.CreateAccessKey(ctx, t.ID, "default", ScopeFull)
		if err != nil {
			return nil, err
		}
		out := map[string]any{"User": toUserDTO(t), "AccessKey": toKeyDTO(key)}
		if onCreateUser != nil {
			if err := onCreateUser(ctx, t); err != nil {
				out["ProvisioningWarning"] = err.Error()
			}
		}
		return out, nil
	})

	reg("GetUser", openapi.AuthRoot, "Queries a user by id or name.", func(ctx context.Context, req *openapi.Request) (any, error) {
		var in struct {
			UserID   int64  `json:"UserId"`
			UserName string `json:"UserName"`
		}
		if err := req.Bind(&in); err != nil {
			return nil, err
		}
		var t *Tenant
		var err error
		switch {
		case in.UserID > 0:
			t, err = st.GetTenant(ctx, in.UserID)
		case in.UserName != "":
			t, err = st.GetTenantByName(ctx, in.UserName)
		default:
			return nil, openapi.MissingParameter("UserId")
		}
		if err != nil {
			return nil, err
		}
		return map[string]any{"User": toUserDTO(t)}, nil
	})

	reg("ListUsers", openapi.AuthRoot, "Lists users.", func(ctx context.Context, req *openapi.Request) (any, error) {
		pageNo, err := req.Int64Default("PageNo", 1)
		if err != nil {
			return nil, err
		}
		pageSize, err := req.Int64Default("PageSize", 20)
		if err != nil {
			return nil, err
		}
		tenants, total, err := st.ListTenants(ctx, int(pageNo), int(pageSize))
		if err != nil {
			return nil, err
		}
		users := make([]UserDTO, 0, len(tenants))
		for i := range tenants {
			users = append(users, toUserDTO(&tenants[i]))
		}
		return map[string]any{"Users": users, "Total": total, "PageNo": pageNo, "PageSize": pageSize}, nil
	})

	reg("UpdateUser", openapi.AuthRoot, "Enables, disables or renames a user.", func(ctx context.Context, req *openapi.Request) (any, error) {
		var in struct {
			UserID      int64  `json:"UserId" validate:"required"`
			Status      string `json:"Status"`
			NewUserName string `json:"NewUserName"`
		}
		if err := req.Bind(&in); err != nil {
			return nil, err
		}
		if err := st.UpdateTenant(ctx, in.UserID, in.Status, in.NewUserName); err != nil {
			return nil, err
		}
		t, err := st.GetTenant(ctx, in.UserID)
		if err != nil {
			return nil, err
		}
		return map[string]any{"User": toUserDTO(t)}, nil
	})

	reg("DeleteUser", openapi.AuthRoot, "Deletes a user and all of its access keys.", func(ctx context.Context, req *openapi.Request) (any, error) {
		id, err := req.Int64("UserId")
		if err != nil {
			return nil, err
		}
		if id == 0 {
			return nil, openapi.MissingParameter("UserId")
		}
		if err := st.DeleteTenant(ctx, id); err != nil {
			return nil, err
		}
		return map[string]any{}, nil
	})

	// Access key management: a tenant may manage its own keys; root may
	// manage any tenant's keys by passing UserId.
	target := func(req *openapi.Request) (int64, error) {
		if req.Principal.Role == openapi.RoleRoot {
			id, err := req.Int64("UserId")
			if err != nil {
				return 0, err
			}
			if id == 0 {
				return 0, openapi.MissingParameter("UserId")
			}
			return id, nil
		}
		return req.TenantID(), nil
	}

	reg("CreateAccessKey", openapi.AuthUser, "Creates an access key for a user. Scope is full (default) or readonly; a readonly key may only call query actions.", func(ctx context.Context, req *openapi.Request) (any, error) {
		id, err := target(req)
		if err != nil {
			return nil, err
		}
		key, err := st.CreateAccessKey(ctx, id, req.String("Name"), req.String("Scope"))
		if err != nil {
			return nil, err
		}
		return map[string]any{"AccessKey": toKeyDTO(key)}, nil
	})

	reg("ListAccessKeys", openapi.AuthUser, "Lists the access keys of a user.", func(ctx context.Context, req *openapi.Request) (any, error) {
		id, err := target(req)
		if err != nil {
			return nil, err
		}
		keys, err := st.ListAccessKeys(ctx, id)
		if err != nil {
			return nil, err
		}
		out := make([]AccessKeyDTO, 0, len(keys))
		for i := range keys {
			out = append(out, toKeyDTO(&keys[i]))
		}
		return map[string]any{"AccessKeys": out}, nil
	})

	reg("UpdateAccessKey", openapi.AuthUser, "Enables or disables an access key.", func(ctx context.Context, req *openapi.Request) (any, error) {
		id, err := target(req)
		if err != nil {
			return nil, err
		}
		var in struct {
			AccessKeyID string `json:"AccessKeyId" validate:"required"`
			Status      string `json:"Status" validate:"required"`
		}
		if err := req.Bind(&in); err != nil {
			return nil, err
		}
		if err := st.UpdateAccessKey(ctx, id, in.AccessKeyID, in.Status); err != nil {
			return nil, err
		}
		return map[string]any{}, nil
	})

	reg("DeleteAccessKey", openapi.AuthUser, "Deletes an access key.", func(ctx context.Context, req *openapi.Request) (any, error) {
		id, err := target(req)
		if err != nil {
			return nil, err
		}
		ak := req.String("AccessKeyId")
		if ak == "" {
			return nil, openapi.MissingParameter("AccessKeyId")
		}
		if err := st.DeleteAccessKey(ctx, id, ak); err != nil {
			return nil, err
		}
		return map[string]any{}, nil
	})
}
