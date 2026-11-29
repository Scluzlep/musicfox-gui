//go:build windows

package config

import (
	"strings"
	"sync"

	"golang.org/x/sys/windows"
)

var restrictedDirs sync.Map

func restrictDirACL(dir string) {
	clean := absCleanPath(dir)
	if clean == "" {
		return
	}
	key := strings.ToLower(clean)
	if _, loaded := restrictedDirs.LoadOrStore(key, struct{}{}); loaded {
		return
	}

	tu, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil || tu == nil || tu.User.Sid == nil {
		return
	}
	sidStr := tu.User.Sid.String()
	if sidStr == "" {
		return
	}
	// Protect against inherited world/Users ACEs on shared directories while keeping SYSTEM, Administrators, and current owner full control.
	sddl := "D:PAI(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)"
	if sidStr != "S-1-5-18" && sidStr != "S-1-5-32-544" {
		sddl += "(A;OICI;FA;;;" + sidStr + ")"
	}
	sd, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		return
	}
	dacl, _, err := sd.DACL()
	if err != nil || dacl == nil {
		return
	}
	_ = windows.SetNamedSecurityInfo(
		clean,
		windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION,
		nil,
		nil,
		dacl,
		nil,
	)
}
