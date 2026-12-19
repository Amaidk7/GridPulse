package auth

import "testing"

func TestPermissionMatrix(t *testing.T) {
	allow := map[Role][]Permission{
		RoleOperator:        {PermRead, PermAlertAck, PermReservationWrite},
		RoleSiteManager:     {PermRead, PermAlertAck, PermReservationWrite, PermCommandSend, PermPowerPolicyWrite},
		RoleSupportEngineer: {PermRead, PermAlertAck, PermCommandSend, PermAuditRead},
		RoleTenantAdmin:     AllPermissions,
	}
	for role, perms := range allow {
		set := map[Permission]bool{}
		for _, p := range perms {
			set[p] = true
		}
		for _, p := range AllPermissions {
			if Can(role, p) != set[p] {
				t.Errorf("role %s permission %s: got %v want %v", role, p, Can(role, p), set[p])
			}
		}
	}
}

func TestUnknownRoleCanDoNothing(t *testing.T) {
	for _, p := range AllPermissions {
		if Can(Role("hacker"), p) || Can(Role(""), p) {
			t.Fatalf("unknown role must not have %s", p)
		}
	}
	if ValidRole("hacker") || !ValidRole("operator") {
		t.Fatal("ValidRole is wrong")
	}
}

func TestOnlyAdminCanManageUsersAndCredentials(t *testing.T) {
	for _, role := range []Role{RoleOperator, RoleSiteManager, RoleSupportEngineer} {
		if Can(role, PermUserManage) || Can(role, PermStationCredentials) {
			t.Fatalf("%s must not manage users or station credentials", role)
		}
	}
}
