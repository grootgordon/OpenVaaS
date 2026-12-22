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

// RegisterAdminActions exposes the same account and key API on both products.
func RegisterAdminActions(srv *openapi.Server, st *Store, onCreateUser func(context.Context, *Tenant) error) {
	register(srv, "CreateUser", openapi.AuthRoot, "Creates a user with an initial access key.",
		func(ctx context.Context, req *openapi.Request, in *CreateUserRequest) (*CreateUserResponse, error) {
			t, err := st.CreateTenant(ctx, in.UserName, in.Role, in.UserID)
			if err != nil {
				return nil, err
			}
			key, err := st.CreateAccessKey(ctx, t.ID, "default", ScopeFull)
			if err != nil {
				return nil, err
			}
			out := &CreateUserResponse{User: toUserDTO(t), AccessKey: toKeyDTO(key)}
			if onCreateUser != nil {
				if err := onCreateUser(ctx, t); err != nil {
					out.ProvisioningWarning = err.Error()
				}
			}
			return out, nil
		})
	register(srv, "GetUser", openapi.AuthRoot, "Queries a user by id or name.",
		func(ctx context.Context, req *openapi.Request, in *GetUserRequest) (*GetUserResponse, error) {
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
			return &GetUserResponse{User: toUserDTO(t)}, nil
		})
	register(srv, "ListUsers", openapi.AuthRoot, "Lists users.",
		func(ctx context.Context, req *openapi.Request, in *ListUsersRequest) (*ListUsersResponse, error) {
			if in.PageNo < 1 {
				in.PageNo = 1
			}
			if in.PageSize < 1 || in.PageSize > 100 {
				in.PageSize = 20
			}
			tenants, total, err := st.ListTenants(ctx, int(in.PageNo), int(in.PageSize))
			if err != nil {
				return nil, err
			}
			users := make([]UserDTO, 0, len(tenants))
			for i := range tenants {
				users = append(users, toUserDTO(&tenants[i]))
			}
			return &ListUsersResponse{Users: users, Total: total, PageNo: in.PageNo, PageSize: in.PageSize}, nil
		})
	register(srv, "UpdateUser", openapi.AuthRoot, "Enables, disables or renames a user.",
		func(ctx context.Context, req *openapi.Request, in *UpdateUserRequest) (*UpdateUserResponse, error) {
			if err := st.UpdateTenant(ctx, in.UserID, in.Status, in.NewUserName); err != nil {
				return nil, err
			}
			t, err := st.GetTenant(ctx, in.UserID)
			if err != nil {
				return nil, err
			}
			return &UpdateUserResponse{User: toUserDTO(t)}, nil
		})
	register(srv, "DeleteUser", openapi.AuthRoot, "Deletes a user and all of its access keys.",
		func(ctx context.Context, req *openapi.Request, in *DeleteUserRequest) (*DeleteUserResponse, error) {
			return &DeleteUserResponse{}, st.DeleteTenant(ctx, in.UserID)
		})

	// Always use the owner resolved by the gateway, including on admin calls.
	register(srv, "CreateAccessKey", openapi.AuthUser, "Creates an access key with full or readonly scope.",
		func(ctx context.Context, req *openapi.Request, in *CreateAccessKeyRequest) (*CreateAccessKeyResponse, error) {
			key, err := st.CreateAccessKey(ctx, req.TenantID(), in.Name, in.Scope)
			if err != nil {
				return nil, err
			}
			return &CreateAccessKeyResponse{AccessKey: toKeyDTO(key)}, nil
		})
	register(srv, "ListAccessKeys", openapi.AuthUser, "Lists access keys without their secrets.",
		func(ctx context.Context, req *openapi.Request, in *ListAccessKeysRequest) (*ListAccessKeysResponse, error) {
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
			return &ListAccessKeysResponse{AccessKeys: out}, nil
		})
	register(srv, "UpdateAccessKey", openapi.AuthUser, "Enables or disables an access key.",
		func(ctx context.Context, req *openapi.Request, in *UpdateAccessKeyRequest) (*UpdateAccessKeyResponse, error) {
			return &UpdateAccessKeyResponse{}, st.UpdateAccessKey(ctx, req.TenantID(), in.TargetAccessKeyID, in.Status)
		})
	register(srv, "DeleteAccessKey", openapi.AuthUser, "Deletes an access key.",
		func(ctx context.Context, req *openapi.Request, in *DeleteAccessKeyRequest) (*DeleteAccessKeyResponse, error) {
			return &DeleteAccessKeyResponse{}, st.DeleteAccessKey(ctx, req.TenantID(), in.TargetAccessKeyID)
		})
}

func register[I, O any](srv *openapi.Server, name string, level openapi.AuthLevel, doc string, h openapi.TypedHandler[I, O]) {
	openapi.RegisterTyped(srv, AdminVersion, name, level, doc, func(ctx context.Context, req *openapi.Request, in *I) (*O, error) {
		if err := req.Bind(in); err != nil {
			return nil, err
		}
		return h(ctx, req, in)
	})
	if level == openapi.AuthUser {
		srv.SetUserScope(name, openapi.UserScopeAccessKeys)
	}
}
