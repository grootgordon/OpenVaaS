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

	reg("CreateUser", openapi.AuthRoot, "Creates a user with an initial access key.", func(ctx context.Context, req *openapi.Request) (any, error) {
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

	regKeys := func(name, doc string, h openapi.Handler) {
		reg(name, openapi.AuthUser, doc, h)
		srv.SetUserScope(name, openapi.UserScopeAccessKeys)
	}

	regKeys("CreateAccessKey", "Creates an access key for a user. Scope is full (default) or readonly; a readonly key may only call query actions.", func(ctx context.Context, req *openapi.Request) (any, error) {
		key, err := st.CreateAccessKey(ctx, req.TenantID(), req.String("Name"), req.String("Scope"))
		if err != nil {
			return nil, err
		}
		return map[string]any{"AccessKey": toKeyDTO(key)}, nil
	})

	regKeys("ListAccessKeys", "Lists the access keys of a user.", func(ctx context.Context, req *openapi.Request) (any, error) {
		if req.Principal.Role == openapi.RoleRoot {
			if _, err := st.GetTenant(ctx, req.TenantID()); err != nil {
				return nil, err
			}
		}
		keys, err := st.ListAccessKeys(ctx, req.TenantID())
		if err != nil {
			return nil, err
		}
		out := make([]AccessKeyDTO, 0, len(keys))
		for i := range keys {
			out = append(out, toKeyDTO(&keys[i]))
		}
		return map[string]any{"AccessKeys": out}, nil
	})

	regKeys("UpdateAccessKey", "Enables or disables an access key.", func(ctx context.Context, req *openapi.Request) (any, error) {
		var in struct {
			TargetAccessKeyID string `json:"TargetAccessKeyId" validate:"required"`
			Status            string `json:"Status" validate:"required"`
		}
		if err := req.Bind(&in); err != nil {
			return nil, err
		}
		if err := st.UpdateAccessKey(ctx, req.TenantID(), in.TargetAccessKeyID, in.Status); err != nil {
			return nil, err
		}
		return map[string]any{}, nil
	})

	regKeys("DeleteAccessKey", "Deletes an access key.", func(ctx context.Context, req *openapi.Request) (any, error) {
		ak := req.String("TargetAccessKeyId")
		if ak == "" {
			return nil, openapi.MissingParameter("TargetAccessKeyId")
		}
		if err := st.DeleteAccessKey(ctx, req.TenantID(), ak); err != nil {
			return nil, err
		}
		return map[string]any{}, nil
	})
}
