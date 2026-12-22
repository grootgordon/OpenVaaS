package openapi

import (
	"context"
	"strconv"
	"strings"
)

// UserScope describes how an action selects the account it acts on.
type UserScope uint8

const (
	UserScopePrincipal UserScope = iota
	UserScopeResource
	UserScopeAccessKeys
	UserScopeAudit
)

// DelegatedUserValidator is implemented by authenticators that can check
// whether a user is an active target for a delegated resource call.
type DelegatedUserValidator interface {
	ValidateDelegatedUser(ctx context.Context, userID int64) error
}

func (s *Server) resolveUserScope(ctx context.Context, req *Request, scope UserScope) (int64, error) {
	role := req.Principal.Role
	if (role == RoleUser || role == RoleService) && req.Principal.TenantID <= 0 {
		return 0, Forbidden("The authenticated user ID must be positive")
	}
	if scope == UserScopePrincipal || role == RoleUser {
		return req.Principal.TenantID, nil
	}

	if role == RoleService && scope == UserScopeAccessKeys {
		return 0, Forbidden("Service accounts cannot manage access keys")
	}

	userID, hasUser, err := req.userIDParam("UserId")
	if err != nil {
		return 0, err
	}
	legacyID, hasLegacy, err := req.userIDParam("TenantId")
	if err != nil {
		return 0, err
	}

	switch role {
	case RoleService:
		if hasUser {
			return 0, InvalidParameter("Only root can select a user by UserId")
		}
		if scope == UserScopeAudit {
			if hasLegacy {
				return 0, Forbidden("Service accounts can only view their own operation logs")
			}
			return req.Principal.TenantID, nil
		}
		if !hasLegacy {
			return 0, MissingParameter("TenantId")
		}
		userID = legacyID
	case RoleRoot:
		if hasLegacy && scope == UserScopeAccessKeys {
			return 0, InvalidParameter("Use UserId to select the owner of the access keys")
		}
		if hasUser && hasLegacy && userID != legacyID {
			return 0, InvalidParameter("UserId and TenantId must select the same user")
		}
		if !hasUser && hasLegacy {
			userID = legacyID
		}
		if userID == 0 && scope != UserScopeAudit {
			return 0, MissingParameter("UserId")
		}
	default:
		return 0, Forbidden("A user identity is required")
	}

	if scope == UserScopeResource {
		validator, ok := s.Auth.(DelegatedUserValidator)
		if !ok {
			return 0, InternalError("no delegated user validator configured")
		}
		if err := validator.ValidateDelegatedUser(ctx, userID); err != nil {
			return 0, err
		}
	}
	return userID, nil
}

func (r *Request) userIDParam(name string) (int64, bool, error) {
	var id int64
	var found bool
	for key, values := range r.Params {
		prefix, _, nested := strings.Cut(key, ".")
		if !strings.EqualFold(prefix, name) {
			continue
		}
		if nested || found || len(values) != 1 {
			return 0, true, InvalidParameter("%s must be specified once as a positive integer", name)
		}
		value, err := strconv.ParseInt(values[0], 10, 64)
		if err != nil || value <= 0 {
			return 0, true, InvalidParameter("%s must be a positive integer", name)
		}
		id, found = value, true
	}
	return id, found, nil
}
