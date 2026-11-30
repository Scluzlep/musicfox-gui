//go:build windows

package win32

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"golang.org/x/sys/windows/registry"
)

func TestBuildAndParseSilentTaskXML(t *testing.T) {
	sid := "S-1-5-21-100-200-300-1001"
	exe := `E:\Program Files\MusicFox & Audio\musicfox-core.exe`

	t.Run("on_demand_only", func(t *testing.T) {
		xmlStr, err := BuildSilentTaskXML(exe, sid, false)
		if err != nil {
			t.Fatalf("BuildSilentTaskXML: %v", err)
		}
		if !strings.Contains(xmlStr, "<DisallowStartIfOnBatteries>false</DisallowStartIfOnBatteries>") {
			t.Fatalf("expected DisallowStartIfOnBatteries=false in XML")
		}
		if !strings.Contains(xmlStr, "<StopIfGoingOnBatteries>false</StopIfGoingOnBatteries>") {
			t.Fatalf("expected StopIfGoingOnBatteries=false in XML")
		}
		if !strings.Contains(xmlStr, "<ExecutionTimeLimit>PT0S</ExecutionTimeLimit>") {
			t.Fatalf("expected ExecutionTimeLimit=PT0S in XML")
		}
		st, err := ParseSilentTaskXML(xmlStr)
		if err != nil {
			t.Fatalf("ParseSilentTaskXML: %v", err)
		}
		if !st.Exists || !st.RunHighest || !st.HasEventTrigger || st.HasLogonTrigger {
			t.Fatalf("unexpected parsed status: %+v", st)
		}
		if !SameExePath(st.Command, exe) {
			t.Fatalf("Command = %q, want %q", st.Command, exe)
		}
		if st.Arguments != "--from-task" {
			t.Fatalf("Arguments = %q, want --from-task", st.Arguments)
		}
	})

	t.Run("with_logon_trigger", func(t *testing.T) {
		xmlStr, err := BuildSilentTaskXML(exe, sid, true)
		if err != nil {
			t.Fatalf("BuildSilentTaskXML(autoStart=true): %v", err)
		}
		st, err := ParseSilentTaskXML(xmlStr)
		if err != nil {
			t.Fatalf("ParseSilentTaskXML(autoStart=true): %v", err)
		}
		if !st.Exists || !st.RunHighest || !st.HasEventTrigger || !st.HasLogonTrigger {
			t.Fatalf("unexpected parsed status with autostart: %+v", st)
		}
		if !SameExePath(st.Command, exe) {
			t.Fatalf("Command = %q, want %q", st.Command, exe)
		}
	})

	t.Run("rejects_empty_exe_and_bad_sid", func(t *testing.T) {
		if _, err := BuildSilentTaskXML("", sid, false); err == nil {
			t.Fatal("expected error for empty coreExe")
		}
		if _, err := BuildSilentTaskXML(exe, "not-a-sid", false); err == nil {
			t.Fatal("expected error for invalid SID")
		}
	})
}

func TestExtractExeFromCommandAndSameExePath(t *testing.T) {
	cases := []struct {
		raw  string
		want string
	}{
		{`"E:\Program Files\MusicFox\musicfox-core.exe" --autostart`, `E:\Program Files\MusicFox\musicfox-core.exe`},
		{`E:\MusicFox\musicfox-core.exe --autostart`, `E:\MusicFox\musicfox-core.exe`},
		{`E:\Program Files\MusicFox\musicfox-core.exe --from-task`, `E:\Program Files\MusicFox\musicfox-core.exe`},
		{`E:\MusicFox\musicfox-core.exe`, `E:\MusicFox\musicfox-core.exe`},
		{``, ``},
	}
	for _, tc := range cases {
		if got := ExtractExeFromCommand(tc.raw); got != tc.want {
			t.Fatalf("ExtractExeFromCommand(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}
	if !SameExePath(`"e:\MusicFox\.\musicfox-core.exe"`, `E:\MusicFox\musicfox-core.exe`) {
		t.Fatal("expected SameExePath to normalize quotes, dot segments, and case")
	}
}

func TestIsolatedRegistryRunHelpers(t *testing.T) {
	subKey := fmt.Sprintf(`Software\MusicFoxUnitTest_%d`, os.Getpid())
	t.Cleanup(func() {
		_ = registry.DeleteKey(registry.CURRENT_USER, subKey)
	})

	exe := `E:\App With Spaces\musicfox-core.exe`
	other := `D:\Other\musicfox-core.exe`

	if err := setRegistryRunValue(registry.CURRENT_USER, subKey, runRegValueName, exe, true); err != nil {
		t.Fatalf("setRegistryRunValue(true): %v", err)
	}
	if !isRegistryRunEnabled(registry.CURRENT_USER, subKey, runRegValueName, exe) {
		t.Fatal("expected isRegistryRunEnabled to return true for matching coreExe")
	}
	if isRegistryRunEnabled(registry.CURRENT_USER, subKey, runRegValueName, other) {
		t.Fatal("expected isRegistryRunEnabled to return false for mismatched coreExe")
	}

	if err := setRegistryRunValue(registry.CURRENT_USER, subKey, runRegValueName, "", false); err != nil {
		t.Fatalf("setRegistryRunValue(false): %v", err)
	}
	if isRegistryRunEnabled(registry.CURRENT_USER, subKey, runRegValueName, exe) {
		t.Fatal("expected isRegistryRunEnabled to return false after delete")
	}
}

func TestQuerySilentElevationTaskNonDestructive(t *testing.T) {
	if _, err := QuerySilentElevationTask(); err != nil {
		t.Fatalf("QuerySilentElevationTask unexpected error: %v", err)
	}
}
