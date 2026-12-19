package auth

import "sort"

type Role string

const (
	RoleTenantAdmin     Role = "tenant_admin"
	RoleSiteManager     Role = "site_manager"
	RoleSupportEngineer Role = "support_engineer"
	RoleOperator        Role = "operator"
)

type Permission string

const (
	PermRead               Permission = "read"
	PermAlertAck           Permission = "alert.ack"
	PermReservationWrite   Permission = "reservation.write"
	PermCommandSend        Permission = "command.send"
	PermPowerPolicyWrite   Permission = "power.policy.write"
	PermUserManage         Permission = "user.manage"
	PermAuditRead          Permission = "audit.read"
	PermStationCredentials Permission = "station.credentials"
)

var AllPermissions = []Permission{
	PermRead, PermAlertAck, PermReservationWrite, PermCommandSend,
	PermPowerPolicyWrite, PermUserManage, PermAuditRead, PermStationCredentials,
}

var matrix = map[Role][]Permission{
	RoleTenantAdmin:     AllPermissions,
	RoleSiteManager:     {PermRead, PermAlertAck, PermReservationWrite, PermCommandSend, PermPowerPolicyWrite},
	RoleSupportEngineer: {PermRead, PermAlertAck, PermCommandSend, PermAuditRead},
	RoleOperator:        {PermRead, PermAlertAck, PermReservationWrite},
}

func ValidRole(r string) bool {
	_, ok := matrix[Role(r)]
	return ok
}

// Can: anjaan role ko kuch bhi allowed nahi.
func Can(role Role, p Permission) bool {
	for _, allowed := range matrix[role] {
		if allowed == p {
			return true
		}
	}
	return false
}

func PermissionsFor(role Role) []string {
	out := make([]string, 0, len(matrix[role]))
	for _, p := range matrix[role] {
		out = append(out, string(p))
	}
	sort.Strings(out)
	return out
}
