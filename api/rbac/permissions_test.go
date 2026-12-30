package rbac

import "testing"

func TestRoleHierarchy(t *testing.T) {
	for _, c := range []struct {
		actor, role  string
		assign, edit bool
	}{
		{"super_admin", "super_admin", true, true},
		{"super_admin", "admin", true, true},
		{"admin", "super_admin", false, false},
		{"admin", "admin", true, false},
		{"admin", "locutor", true, true},
		{"locutor", "admin", false, false},
		{"rei", "user", false, false},
		{"super_admin", "rei", false, true},
	} {
		if got := CanAssign(c.actor, c.role); got != c.assign {
			t.Errorf("CanAssign(%s, %s) = %v", c.actor, c.role, got)
		}
		if got := CanEditPermissions(c.actor, c.role); got != c.edit {
			t.Errorf("CanEditPermissions(%s, %s) = %v", c.actor, c.role, got)
		}
	}
}
