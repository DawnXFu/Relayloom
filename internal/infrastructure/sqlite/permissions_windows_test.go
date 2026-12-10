package sqlite

import (
	"testing"

	"golang.org/x/sys/windows"
)

func TestWorkspacePermissionsAllowedOwner(t *testing.T) {
	perms, err := currentWorkspacePermissions()
	if err != nil {
		t.Fatalf("currentWorkspacePermissions() failed: %v", err)
	}
	if perms.user == nil || perms.owner == nil || perms.admins == nil || perms.system == nil {
		t.Fatalf("expected all SIDs populated, got user=%v owner=%v admins=%v system=%v",
			perms.user, perms.owner, perms.admins, perms.system)
	}

	world, err := windows.CreateWellKnownSid(windows.WinWorldSid)
	if err != nil {
		t.Fatal(err)
	}
	builtinUsers, err := windows.CreateWellKnownSid(windows.WinBuiltinUsersSid)
	if err != nil {
		t.Fatal(err)
	}

	// Simulate a non-elevated process (TokenOwner == TokenUser) opening a
	// workspace created earlier while running elevated (Owner == BUILTIN\Administrators).
	nonElevated := workspacePermissions{
		user:   perms.user,
		owner:  perms.user,
		admins: perms.admins,
		system: perms.system,
	}

	cases := []struct {
		name string
		sid  *windows.SID
		want bool
	}{
		{name: "current user", sid: perms.user, want: true},
		{name: "process token owner", sid: perms.owner, want: true},
		{name: "builtin administrators (cross-elevation)", sid: perms.admins, want: true},
		{name: "local system", sid: perms.system, want: false},
		{name: "everyone", sid: world, want: false},
		{name: "builtin users", sid: builtinUsers, want: false},
		{name: "nil sid", sid: nil, want: false},
	}

	for _, tc := range cases {
		if got := nonElevated.isAllowedOwner(tc.sid); got != tc.want {
			t.Errorf("isAllowedOwner(%s) = %v, want %v", tc.name, got, tc.want)
		}
	}
}
