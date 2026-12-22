package identity

// Contract: the named request and response types of the user and access
// key actions. Like the MPS types (internal/mps/contract.go) they are the
// single source of truth for the interface: the handlers bind and return
// them, and the generator derives OpenAPI documents, TypeScript clients and
// the contract snapshot from them.
//
// Both services register these actions. Users manage their own keys.
// Root selects the owner with UserID. Service accounts cannot manage keys.

// ---------------------------------------------------------------- users

// CreateUserRequest creates a user (tenant) together with its first access
// key.
type CreateUserRequest struct {
	// UserName is the name of the user; it is unique.
	UserName string `json:"UserName" validate:"required"`
	// Role is user (the default) or service.
	Role string `json:"Role"`
	// UserID is an explicit user id. The platform assigns one (1001 and
	// up) when it is 0.
	UserID int64 `json:"UserId"`
}

// CreateUserResponse is the created user and its first access key.
type CreateUserResponse struct {
	// User is the created user.
	User UserDTO `json:"User"`
	// AccessKey is the first access key. Its secret is only returned here.
	AccessKey AccessKeyDTO `json:"AccessKey"`
	// ProvisioningWarning is set when the user exists but its resources
	// could not be provisioned yet; provisioning is retried on first use.
	ProvisioningWarning string `json:"ProvisioningWarning,omitempty"`
}

// GetUserRequest queries a user by id or by name.
type GetUserRequest struct {
	// UserID is the user to return.
	UserID int64 `json:"UserId"`
	// UserName is the user to return when UserID is 0.
	UserName string `json:"UserName"`
}

// GetUserResponse is the user.
type GetUserResponse struct {
	// User is the user.
	User UserDTO `json:"User"`
}

// ListUsersRequest lists users.
type ListUsersRequest struct {
	// PageNo is the page number, starting at 1.
	PageNo int64 `json:"PageNo"`
	// PageSize is the page size; 20 by default.
	PageSize int64 `json:"PageSize"`
}

// ListUsersResponse is a page of users.
type ListUsersResponse struct {
	// Users are the users of this page.
	Users []UserDTO `json:"Users"`
	// Total is the number of users.
	Total int64 `json:"Total"`
	// PageNo is the page number of this page.
	PageNo int64 `json:"PageNo"`
	// PageSize is the page size of this page.
	PageSize int64 `json:"PageSize"`
}

// UpdateUserRequest enables, disables or renames a user.
type UpdateUserRequest struct {
	// UserID is the user to update.
	UserID int64 `json:"UserId" validate:"required"`
	// Status is Active or Disabled; the current status when omitted.
	Status string `json:"Status"`
	// NewUserName is the new name; the current name when omitted.
	NewUserName string `json:"NewUserName"`
}

// UpdateUserResponse is the updated user.
type UpdateUserResponse struct {
	// User is the updated user.
	User UserDTO `json:"User"`
}

// DeleteUserRequest deletes a user and all of its access keys.
type DeleteUserRequest struct {
	// UserID is the user to delete.
	UserID int64 `json:"UserId" validate:"required"`
}

// DeleteUserResponse is empty.
type DeleteUserResponse struct{}

// ---------------------------------------------------------------- access keys

// CreateAccessKeyRequest creates an access key for a user.
type CreateAccessKeyRequest struct {
	// UserID selects the key owner for administrators only.
	UserID int64 `json:"UserId"`
	// Name is a note about the key's purpose.
	Name string `json:"Name"`
	// Scope is full (the default) or readonly. A readonly key may only
	// call query actions.
	Scope string `json:"Scope"`
}

// CreateAccessKeyResponse is the created access key.
type CreateAccessKeyResponse struct {
	// AccessKey is the created key. Its secret is only returned here.
	AccessKey AccessKeyDTO `json:"AccessKey"`
}

// ListAccessKeysRequest lists the access keys of a user.
type ListAccessKeysRequest struct {
	// UserID is the user whose keys are listed. Only root passes it.
	UserID int64 `json:"UserId"`
}

// ListAccessKeysResponse lists the access keys; secrets are never returned.
type ListAccessKeysResponse struct {
	// AccessKeys are the keys of the user.
	AccessKeys []AccessKeyDTO `json:"AccessKeys"`
}

// UpdateAccessKeyRequest enables or disables an access key.
type UpdateAccessKeyRequest struct {
	// UserID is the user the key belongs to. Only root passes it.
	UserID int64 `json:"UserId"`
	// TargetAccessKeyID is the key to update.
	TargetAccessKeyID string `json:"TargetAccessKeyId" validate:"required"`
	// Status is Active or Disabled.
	Status string `json:"Status" validate:"required"`
}

// UpdateAccessKeyResponse is empty.
type UpdateAccessKeyResponse struct{}

// DeleteAccessKeyRequest deletes an access key.
type DeleteAccessKeyRequest struct {
	// UserID is the user the key belongs to. Only root passes it.
	UserID int64 `json:"UserId"`
	// TargetAccessKeyID is the key to delete.
	TargetAccessKeyID string `json:"TargetAccessKeyId" validate:"required"`
}

// DeleteAccessKeyResponse is empty.
type DeleteAccessKeyResponse struct{}
