package permissionsservice

import (
	"errors"
	"slices"

	"odiup/api/internal/db"
	"odiup/api/internal/db/queries"
	"odiup/api/internal/utils"
)

type UserModificationPermissions struct {
	IsSuperAdmin     bool
	IsNormalAdmin    bool
	IsBothAdmin      bool
	IsOwnerOfAccount bool
}

type PermissionsService struct {
}

func NewPermissionsService() *PermissionsService {
	return &PermissionsService{}
}

// GetAuditActorInfo returns the corresponding audit module and actor role based on permissions
func (p *UserModificationPermissions) GetAuditActorInfo() (moduleName string, actorRole string) {
	if p.IsOwnerOfAccount {
		moduleName = db.ModuleUsers
		actorRole = db.ActorRoleUser
	} else if p.IsBothAdmin {
		moduleName = db.ModuleAdmin
		actorRole = db.ActorRoleAdmin
	} else {
		moduleName = db.ModuleUsers
		actorRole = db.ActorRoleUser
	}
	return moduleName, actorRole
}

// CheckUserModificationPermission verifies if the requester (identified by claims) has the necessary
// permissions to modify the specified user's details. It enforces the following rules:
//   - Account owners can modify their own account.
//   - Admins/super admins can modify accounts.
//   - Normal admins cannot modify super admin accounts.
//
// If permissions are insufficient, it returns false and an error with the reason.
func (s *PermissionsService) CheckUserModificationPermission(claims *utils.JWTClaims, userDetails queries.UserWithPlaces) (bool, UserModificationPermissions, error) {
	perms := UserModificationPermissions{
		IsSuperAdmin:     claims.HasRole("super_admin"),
		IsNormalAdmin:    claims.HasRole("admin"),
		IsBothAdmin:      claims.HasAnyRole("admin", "super_admin"),
		IsOwnerOfAccount: claims.UserID == userDetails.ID,
	}

	// if admin is not a super admin, they cannot edit super admin account
	if perms.IsNormalAdmin && !perms.IsSuperAdmin && slices.Contains(userDetails.Roles.RolesCode, "super_admin") {
		return false, perms, errors.New("Forbidden: admin cannot edit super admin account")
	}

	// if the viewer is not the owner, then they should be an admin
	if !perms.IsOwnerOfAccount && !perms.IsBothAdmin {
		return false, perms, errors.New("Forbidden: not owner of account: insufficient permissions")
	}

	return true, perms, nil
}
