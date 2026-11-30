//go:build windows

package win32

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unsafe"

	ole "github.com/go-ole/go-ole"
	"github.com/go-ole/go-ole/oleutil"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"github.com/Scluzlep/musicfox-gui/internal/config"
)

const (
	SilentTaskName           = "MusicFoxCore"
	EventSourceName          = "MusicFox"
	SilentLaunchEventID      = uint32(1001)
	runRegKeyPath            = `Software\Microsoft\Windows\CurrentVersion\Run`
	runRegValueName          = "MusicFox"
	eventLogAppSourceRegPath = `SYSTEM\CurrentControlSet\Services\EventLog\Application\` + EventSourceName
)

var (
	advapi32                  = syscall.NewLazyDLL("advapi32.dll")
	procShellExecuteExW       = shell32.NewProc("ShellExecuteExW")
	procRegisterEventSourceW  = advapi32.NewProc("RegisterEventSourceW")
	procDeregisterEventSource = advapi32.NewProc("DeregisterEventSource")
	procReportEventW          = advapi32.NewProc("ReportEventW")
)

// TaskStatus describes the inspected configuration of the MusicFoxCore scheduled task.
type TaskStatus struct {
	Exists          bool
	Enabled         bool
	Command         string
	Arguments       string
	RunHighest      bool
	HasLogonTrigger bool
	HasEventTrigger bool
}

type shellExecuteInfoW struct {
	cbSize       uint32
	fMask        uint32
	hwnd         uintptr
	lpVerb       *uint16
	lpFile       *uint16
	lpParameters *uint16
	lpDirectory  *uint16
	nShow        int32
	hInstApp     uintptr
	lpIDList     uintptr
	lpClass      *uint16
	hkeyClass    uintptr
	dwHotKey     uint32
	hIconMonitor uintptr
	hProcess     uintptr
}

// SameExePath reports whether two executable paths refer to the same canonical binary.
func SameExePath(a, b string) bool {
	ca := strings.TrimSpace(strings.Trim(strings.TrimSpace(a), `"`))
	cb := strings.TrimSpace(strings.Trim(strings.TrimSpace(b), `"`))
	if ca == "" || cb == "" || ca == "." || cb == "." {
		return false
	}
	absA, errA := filepath.Abs(filepath.Clean(ca))
	if errA == nil {
		ca = absA
	} else {
		ca = filepath.Clean(ca)
	}
	absB, errB := filepath.Abs(filepath.Clean(cb))
	if errB == nil {
		cb = absB
	} else {
		cb = filepath.Clean(cb)
	}
	if strings.EqualFold(ca, cb) {
		return true
	}
	if fiA, err1 := os.Stat(ca); err1 == nil {
		if fiB, err2 := os.Stat(cb); err2 == nil {
			return os.SameFile(fiA, fiB)
		}
	}
	return false
}

// CurrentUserSID returns the current Windows token user SID string.
func CurrentUserSID() (string, error) {
	tu, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return "", err
	}
	if tu == nil || tu.User.Sid == nil {
		return "", errors.New("current user SID unavailable")
	}
	sid := strings.TrimSpace(tu.User.Sid.String())
	if sid == "" {
		return "", errors.New("empty current user SID")
	}
	return sid, nil
}

func xmlEscapeText(s string) (string, error) {
	var buf bytes.Buffer
	if err := xml.EscapeText(&buf, []byte(s)); err != nil {
		return "", err
	}
	return buf.String(), nil
}

// BuildSilentTaskXML renders a Task Scheduler 1.2 XML definition for running coreExe elevated in the interactive session.
func BuildSilentTaskXML(coreExe, userSID string, autoStart bool) (string, error) {
	trimmedExe := strings.TrimSpace(strings.Trim(strings.TrimSpace(coreExe), `"`))
	if trimmedExe == "" || trimmedExe == "." {
		return "", errors.New("core executable path cannot be empty")
	}
	absCore, err := filepath.Abs(filepath.Clean(trimmedExe))
	if err != nil {
		return "", fmt.Errorf("resolve core executable path: %w", err)
	}
	workDir := filepath.Dir(absCore)

	sid := strings.TrimSpace(userSID)
	if sid == "" {
		sid, err = CurrentUserSID()
		if err != nil {
			return "", err
		}
	}
	if _, err := windows.StringToSid(sid); err != nil {
		return "", fmt.Errorf("invalid user SID %q: %w", sid, err)
	}

	escExe, err := xmlEscapeText(absCore)
	if err != nil {
		return "", err
	}
	escWorkDir, err := xmlEscapeText(workDir)
	if err != nil {
		return "", err
	}
	escSID, err := xmlEscapeText(sid)
	if err != nil {
		return "", err
	}

	var logonBlock string
	if autoStart {
		logonBlock = fmt.Sprintf(`    <LogonTrigger>
      <Enabled>true</Enabled>
      <UserId>%s</UserId>
      <Delay>PT2S</Delay>
    </LogonTrigger>
`, escSID)
	}

	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-16"?>
<Task version="1.2" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">
  <RegistrationInfo>
    <Author>MusicFox</Author>
    <Description>MusicFox silent elevation core service and optional auto-start</Description>
  </RegistrationInfo>
  <Triggers>
    <EventTrigger>
      <Enabled>true</Enabled>
      <Subscription>&lt;QueryList&gt;&lt;Query Id="0" Path="Application"&gt;&lt;Select Path="Application"&gt;*[System[Provider[@Name='MusicFox'] and EventID=1001]]&lt;/Select&gt;&lt;/Query&gt;&lt;/QueryList&gt;</Subscription>
    </EventTrigger>
%s  </Triggers>
  <Principals>
    <Principal id="Author">
      <UserId>%s</UserId>
      <LogonType>InteractiveToken</LogonType>
      <RunLevel>HighestAvailable</RunLevel>
    </Principal>
  </Principals>
  <Settings>
    <MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy>
    <DisallowStartIfOnBatteries>false</DisallowStartIfOnBatteries>
    <StopIfGoingOnBatteries>false</StopIfGoingOnBatteries>
    <AllowHardTerminate>true</AllowHardTerminate>
    <StartWhenAvailable>false</StartWhenAvailable>
    <RunOnlyIfNetworkAvailable>false</RunOnlyIfNetworkAvailable>
    <IdleSettings>
      <StopOnIdleEnd>false</StopOnIdleEnd>
      <RestartOnIdle>false</RestartOnIdle>
    </IdleSettings>
    <AllowStartOnDemand>true</AllowStartOnDemand>
    <Enabled>true</Enabled>
    <Hidden>false</Hidden>
    <RunOnlyIfIdle>false</RunOnlyIfIdle>
    <WakeToRun>false</WakeToRun>
    <ExecutionTimeLimit>PT0S</ExecutionTimeLimit>
    <Priority>5</Priority>
  </Settings>
  <Actions Context="Author">
    <Exec>
      <Command>%s</Command>
      <Arguments>--from-task</Arguments>
      <WorkingDirectory>%s</WorkingDirectory>
    </Exec>
  </Actions>
</Task>
`, logonBlock, escSID, escExe, escWorkDir), nil
}

type taskXMLTriggerEnabled struct {
	Enabled      *bool  `xml:"Enabled"`
	Subscription string `xml:"Subscription"`
}

type taskXMLDoc struct {
	Principals struct {
		Principal []struct {
			RunLevel string `xml:"RunLevel"`
		} `xml:"Principal"`
	} `xml:"Principals"`
	Triggers struct {
		LogonTrigger []taskXMLTriggerEnabled `xml:"LogonTrigger"`
		EventTrigger []taskXMLTriggerEnabled `xml:"EventTrigger"`
	} `xml:"Triggers"`
	Actions struct {
		Exec []struct {
			Command   string `xml:"Command"`
			Arguments string `xml:"Arguments"`
		} `xml:"Exec"`
	} `xml:"Actions"`
}

// ParseSilentTaskXML extracts execution, privilege, and trigger metadata from Task Scheduler XML.
func ParseSilentTaskXML(rawXML string) (TaskStatus, error) {
	var st TaskStatus
	trimmed := strings.TrimSpace(rawXML)
	if trimmed == "" {
		return st, errors.New("empty task XML")
	}

	dec := xml.NewDecoder(strings.NewReader(trimmed))
	// IRegisteredTask.Xml carries an <?xml ... encoding="UTF-16"?> header even after COM BSTR->UTF-8 decoding.
	dec.CharsetReader = func(_ string, input io.Reader) (io.Reader, error) {
		return input, nil
	}

	var doc taskXMLDoc
	if err := dec.Decode(&doc); err != nil {
		return st, fmt.Errorf("parse task XML: %w", err)
	}

	st.Exists = true
	for _, p := range doc.Principals.Principal {
		if strings.EqualFold(strings.TrimSpace(p.RunLevel), "HighestAvailable") {
			st.RunHighest = true
			break
		}
	}
	for _, lt := range doc.Triggers.LogonTrigger {
		if lt.Enabled == nil || *lt.Enabled {
			st.HasLogonTrigger = true
			break
		}
	}
	for _, et := range doc.Triggers.EventTrigger {
		if (et.Enabled == nil || *et.Enabled) &&
			strings.Contains(et.Subscription, EventSourceName) &&
			strings.Contains(et.Subscription, "1001") {
			st.HasEventTrigger = true
			break
		}
	}
	if len(doc.Actions.Exec) > 0 {
		cmd := strings.TrimSpace(doc.Actions.Exec[0].Command)
		cmd = strings.TrimSpace(strings.Trim(cmd, `"`))
		st.Command = cmd
		st.Arguments = strings.TrimSpace(doc.Actions.Exec[0].Arguments)
	}
	return st, nil
}

func formatOleError(op string, err error) error {
	if err == nil {
		return nil
	}
	var oe *ole.OleError
	if errors.As(err, &oe) && oe != nil {
		if ei, ok := oe.SubError().(ole.EXCEPINFO); ok {
			return fmt.Errorf("%s: hresult=0x%08x scode=0x%08x (%w)", op, uint32(oe.Code()), ei.SCODE(), err)
		}
		return fmt.Errorf("%s: hresult=0x%08x (%w)", op, uint32(oe.Code()), err)
	}
	return fmt.Errorf("%s: %w", op, err)
}

func isTaskNotFoundErr(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, windows.ERROR_FILE_NOT_FOUND) || errors.Is(err, windows.ERROR_PATH_NOT_FOUND) {
		return true
	}
	var oe *ole.OleError
	if errors.As(err, &oe) && oe != nil {
		const hresultFileNotFound = 0x80070002
		const hresultPathNotFound = 0x80070003
		code := uint32(oe.Code())
		if code == hresultFileNotFound || code == hresultPathNotFound {
			return true
		}
		if ei, ok := oe.SubError().(ole.EXCEPINFO); ok {
			sc := ei.SCODE()
			if sc == hresultFileNotFound || sc == hresultPathNotFound {
				return true
			}
		}
	}
	lower := strings.ToLower(err.Error())
	return strings.Contains(lower, "0x80070002") || strings.Contains(lower, "0x80070003")
}

func withTaskRootFolder(fn func(folder *ole.IDispatch) error) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	const (
		sFalse          = 1
		rpcEChangedMode = 0x80010106
	)
	initErr := ole.CoInitializeEx(0, ole.COINIT_MULTITHREADED)
	if initErr == nil {
		defer ole.CoUninitialize()
	} else {
		var oe *ole.OleError
		if !errors.As(initErr, &oe) || oe == nil {
			return fmt.Errorf("CoInitializeEx: %w", initErr)
		}
		code := uint32(oe.Code())
		if code == sFalse {
			defer ole.CoUninitialize()
		} else if code != rpcEChangedMode {
			return fmt.Errorf("CoInitializeEx: hresult=0x%08x (%w)", code, initErr)
		}
	}

	unk, err := oleutil.CreateObject("Schedule.Service")
	if err != nil {
		return formatOleError("CreateObject(Schedule.Service)", err)
	}
	defer unk.Release()

	svc, err := unk.QueryInterface(ole.IID_IDispatch)
	if err != nil {
		return formatOleError("QueryInterface(Schedule.Service)", err)
	}
	defer svc.Release()

	connVar, err := oleutil.CallMethod(svc, "Connect")
	if connVar != nil {
		_ = connVar.Clear()
	}
	if err != nil {
		return formatOleError("Schedule.Service.Connect", err)
	}

	folderVar, err := oleutil.CallMethod(svc, "GetFolder", `\`)
	if folderVar != nil {
		defer folderVar.Clear()
	}
	if err != nil {
		return formatOleError(`Schedule.Service.GetFolder(\)`, err)
	}
	if folderVar == nil || folderVar.VT != ole.VT_DISPATCH {
		return errors.New("Schedule.Service.GetFolder did not return IDispatch")
	}
	folder := folderVar.ToIDispatch()
	if folder == nil {
		return errors.New("Schedule.Service.GetFolder returned nil IDispatch")
	}
	return fn(folder)
}

func variantToBool(v *ole.VARIANT) bool {
	if v == nil {
		return false
	}
	if b, ok := v.Value().(bool); ok {
		return b
	}
	return v.VT == ole.VT_BOOL && int16(v.Val) != 0
}

// QuerySilentElevationTask inspects the \MusicFoxCore task via Schedule.Service.
func QuerySilentElevationTask() (TaskStatus, error) {
	var out TaskStatus
	err := withTaskRootFolder(func(folder *ole.IDispatch) error {
		tv, err := oleutil.CallMethod(folder, "GetTask", SilentTaskName)
		if tv != nil {
			defer tv.Clear()
		}
		if err != nil {
			if isTaskNotFoundErr(err) {
				out = TaskStatus{Exists: false}
				return nil
			}
			return formatOleError("GetTask", err)
		}
		if tv == nil || tv.VT != ole.VT_DISPATCH {
			return errors.New("GetTask returned invalid variant")
		}
		task := tv.ToIDispatch()
		if task == nil {
			return errors.New("GetTask returned nil IDispatch")
		}

		ev, err := oleutil.GetProperty(task, "Enabled")
		if ev != nil {
			defer ev.Clear()
		}
		if err != nil {
			return formatOleError("Task.Enabled", err)
		}
		enabled := variantToBool(ev)

		xv, err := oleutil.GetProperty(task, "Xml")
		if xv != nil {
			defer xv.Clear()
		}
		if err != nil {
			return formatOleError("Task.Xml", err)
		}

		parsed, parseErr := ParseSilentTaskXML(xv.ToString())
		if parseErr != nil {
			return parseErr
		}
		parsed.Enabled = enabled
		out = parsed
		return nil
	})
	return out, err
}

// IsSilentElevationTaskInstalledFor reports whether \MusicFoxCore is installed and configured for coreExe.
func IsSilentElevationTaskInstalledFor(coreExe string) bool {
	st, err := QuerySilentElevationTask()
	if err != nil || !st.Exists || !st.Enabled || !st.RunHighest || !st.HasEventTrigger {
		return false
	}
	return SameExePath(st.Command, coreExe)
}

// IsSilentElevationTaskReady reports whether \MusicFoxCore matches coreExe and the desired auto-start trigger state.
func IsSilentElevationTaskReady(coreExe string, wantAutoStart bool) bool {
	st, err := QuerySilentElevationTask()
	if err != nil || !st.Exists || !st.Enabled || !st.RunHighest || !st.HasEventTrigger {
		return false
	}
	return st.HasLogonTrigger == wantAutoStart && SameExePath(st.Command, coreExe)
}

func ensureEventSourceRegistered(enable bool) {
	if !enable {
		_ = registry.DeleteKey(registry.LOCAL_MACHINE, eventLogAppSourceRegPath)
		return
	}
	k, _, err := registry.CreateKey(registry.LOCAL_MACHINE, eventLogAppSourceRegPath, registry.SET_VALUE)
	if err != nil {
		return
	}
	defer k.Close()
	_ = k.SetDWordValue("CustomSource", 1)
}

// RegisterSilentElevationTask registers or updates \MusicFoxCore (requires administrator privilege).
func RegisterSilentElevationTask(coreExe, userSID string, autoStart bool) error {
	sid := strings.TrimSpace(userSID)
	if sid == "" {
		var err error
		sid, err = CurrentUserSID()
		if err != nil {
			return err
		}
	}
	xmlText, err := BuildSilentTaskXML(coreExe, sid, autoStart)
	if err != nil {
		return err
	}

	ensureEventSourceRegistered(true)

	// SDDL allows Administrators/SYSTEM full control and grants the interactive user read + execute access.
	sddl := fmt.Sprintf("D:(A;;FA;;;BA)(A;;FA;;;SY)(A;;FRFX;;;%s)", sid)

	return withTaskRootFolder(func(folder *ole.IDispatch) error {
		const (
			taskCreateOrUpdate        = int32(6)
			taskLogonInteractiveToken = int32(3)
		)
		empty := ole.NewVariant(ole.VT_EMPTY, 0)
		rv, err := oleutil.CallMethod(
			folder,
			"RegisterTask",
			SilentTaskName,
			xmlText,
			taskCreateOrUpdate,
			&empty,
			&empty,
			taskLogonInteractiveToken,
			sddl,
		)
		if rv != nil {
			_ = rv.Clear()
		}
		if err == nil {
			return nil
		}
		rv2, err2 := oleutil.CallMethod(
			folder,
			"RegisterTask",
			SilentTaskName,
			xmlText,
			taskCreateOrUpdate,
			&empty,
			&empty,
			taskLogonInteractiveToken,
			&empty,
		)
		if rv2 != nil {
			_ = rv2.Clear()
		}
		if err2 != nil {
			return formatOleError("RegisterTask", err2)
		}
		return nil
	})
}

// UnregisterSilentElevationTask removes \MusicFoxCore if present (requires administrator privilege).
func UnregisterSilentElevationTask() error {
	err := withTaskRootFolder(func(folder *ole.IDispatch) error {
		dv, err := oleutil.CallMethod(folder, "DeleteTask", SilentTaskName, int32(0))
		if dv != nil {
			_ = dv.Clear()
		}
		if err != nil && !isTaskNotFoundErr(err) {
			return formatOleError("DeleteTask", err)
		}
		return nil
	})
	ensureEventSourceRegistered(false)
	return err
}

func emitLaunchEvent() error {
	if procRegisterEventSourceW.Find() != nil || procReportEventW.Find() != nil || procDeregisterEventSource.Find() != nil {
		return errors.New("advapi32 event log API unavailable")
	}
	srcPtr, err := windows.UTF16PtrFromString(EventSourceName)
	if err != nil {
		return err
	}
	hLog, _, callErr := procRegisterEventSourceW.Call(0, uintptr(unsafe.Pointer(srcPtr)))
	runtime.KeepAlive(srcPtr)
	if hLog == 0 {
		return fmt.Errorf("RegisterEventSourceW: %w", callErr)
	}
	defer procDeregisterEventSource.Call(hLog)

	msgPtr, err := windows.UTF16PtrFromString("MusicFox silent elevation launch trigger")
	if err != nil {
		return err
	}
	const eventlogInformationType = 0x0004
	r, _, callErr := procReportEventW.Call(
		hLog,
		eventlogInformationType,
		0,
		uintptr(SilentLaunchEventID),
		0,
		1,
		0,
		uintptr(unsafe.Pointer(&msgPtr)),
		0,
	)
	runtime.KeepAlive(msgPtr)
	if r == 0 {
		return fmt.Errorf("ReportEventW: %w", callErr)
	}
	return nil
}

// TriggerSilentElevationTask asks Windows Task Scheduler to launch the registered elevated core task without UAC.
func TriggerSilentElevationTask() error {
	runErr := withTaskRootFolder(func(folder *ole.IDispatch) error {
		tv, err := oleutil.CallMethod(folder, "GetTask", SilentTaskName)
		if tv != nil {
			defer tv.Clear()
		}
		if err != nil {
			return formatOleError("GetTask", err)
		}
		if tv == nil || tv.VT != ole.VT_DISPATCH {
			return errors.New("GetTask returned invalid variant")
		}
		task := tv.ToIDispatch()
		if task == nil {
			return errors.New("GetTask returned nil IDispatch")
		}
		empty := ole.NewVariant(ole.VT_EMPTY, 0)
		rv, err := oleutil.CallMethod(task, "Run", &empty)
		if rv != nil {
			_ = rv.Clear()
		}
		if err != nil {
			return formatOleError("Task.Run", err)
		}
		return nil
	})
	if runErr == nil {
		return nil
	}
	// On systems where SchRpcRun blocks Medium-IL callers for HighestAvailable tasks, emit the subscribed EventLog event.
	if evErr := emitLaunchEvent(); evErr == nil {
		return nil
	} else {
		return fmt.Errorf("trigger task failed (%v); event trigger fallback failed: %w", runErr, evErr)
	}
}

// BuildAutoStartRunCommand formats the HKCU\...\Run value command line for coreExe.
func BuildAutoStartRunCommand(coreExe string) (string, error) {
	trimmed := strings.TrimSpace(strings.Trim(strings.TrimSpace(coreExe), `"`))
	if trimmed == "" || trimmed == "." {
		return "", errors.New("core executable path cannot be empty")
	}
	absCore, err := filepath.Abs(filepath.Clean(trimmed))
	if err != nil {
		return "", err
	}
	return syscall.EscapeArg(absCore) + " --autostart", nil
}

// ExtractExeFromCommand extracts the leading executable path from a Windows command line.
func ExtractExeFromCommand(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if strings.HasPrefix(s, `"`) {
		if end := strings.Index(s[1:], `"`); end >= 0 {
			return strings.TrimSpace(s[1 : 1+end])
		}
		return ""
	}
	lower := strings.ToLower(s)
	idx := 0
	for {
		pos := strings.Index(lower[idx:], ".exe")
		if pos < 0 {
			break
		}
		end := idx + pos + 4
		if end == len(s) || s[end] == ' ' || s[end] == '\t' {
			return strings.TrimSpace(s[:end])
		}
		idx = end
	}
	if sp := strings.IndexAny(s, " \t"); sp >= 0 {
		return strings.TrimSpace(s[:sp])
	}
	return s
}

func setRegistryRunValue(root registry.Key, subKey, valueName, coreExe string, enable bool) error {
	if !enable {
		k, err := registry.OpenKey(root, subKey, registry.SET_VALUE)
		if err != nil {
			if errors.Is(err, registry.ErrNotExist) {
				return nil
			}
			return err
		}
		defer k.Close()
		err = k.DeleteValue(valueName)
		if errors.Is(err, registry.ErrNotExist) {
			return nil
		}
		return err
	}
	cmd, err := BuildAutoStartRunCommand(coreExe)
	if err != nil {
		return err
	}
	k, _, err := registry.CreateKey(root, subKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	return k.SetStringValue(valueName, cmd)
}

func isRegistryRunEnabled(root registry.Key, subKey, valueName, coreExe string) bool {
	k, err := registry.OpenKey(root, subKey, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	val, _, err := k.GetStringValue(valueName)
	if err != nil {
		return false
	}
	exe := ExtractExeFromCommand(val)
	return SameExePath(exe, coreExe)
}

// SetRegistryAutoStart writes or deletes the HKCU\...\Run auto-start entry for coreExe.
func SetRegistryAutoStart(enable bool, coreExe string) error {
	return setRegistryRunValue(registry.CURRENT_USER, runRegKeyPath, runRegValueName, coreExe, enable)
}

// IsRegistryAutoStartEnabledFor reports whether HKCU\...\Run points to coreExe.
func IsRegistryAutoStartEnabledFor(coreExe string) bool {
	return isRegistryRunEnabled(registry.CURRENT_USER, runRegKeyPath, runRegValueName, coreExe)
}

// IsUserCancelledError reports whether err corresponds to the user dismissing a UAC consent prompt.
func IsUserCancelledError(err error) bool {
	return errors.Is(err, windows.ERROR_CANCELLED)
}

// RunElevatedWait launches exePath elevated via ShellExecuteExW("runas") and waits until it exits.
func RunElevatedWait(exePath, args, workDir string, timeout time.Duration) error {
	cleanExe := strings.TrimSpace(exePath)
	if cleanExe == "" || cleanExe == "." {
		return os.ErrInvalid
	}
	absExe, err := filepath.Abs(filepath.Clean(cleanExe))
	if err != nil {
		return err
	}
	if strings.TrimSpace(workDir) == "" {
		workDir = filepath.Dir(absExe)
	}

	verbPtr, err := windows.UTF16PtrFromString("runas")
	if err != nil {
		return err
	}
	filePtr, err := windows.UTF16PtrFromString(absExe)
	if err != nil {
		return err
	}
	var argPtr *uint16
	if strings.TrimSpace(args) != "" {
		argPtr, err = windows.UTF16PtrFromString(args)
		if err != nil {
			return err
		}
	}
	dirPtr, err := windows.UTF16PtrFromString(workDir)
	if err != nil {
		return err
	}

	if procShellExecuteExW.Find() != nil {
		return errors.New("ShellExecuteExW unavailable")
	}

	const seeMaskNoCloseProcess = 0x00000040
	sei := shellExecuteInfoW{
		cbSize:       uint32(unsafe.Sizeof(shellExecuteInfoW{})),
		fMask:        seeMaskNoCloseProcess,
		lpVerb:       verbPtr,
		lpFile:       filePtr,
		lpParameters: argPtr,
		lpDirectory:  dirPtr,
		nShow:        windows.SW_HIDE,
	}
	r, _, callErr := procShellExecuteExW.Call(uintptr(unsafe.Pointer(&sei)))
	runtime.KeepAlive(verbPtr)
	runtime.KeepAlive(filePtr)
	runtime.KeepAlive(argPtr)
	runtime.KeepAlive(dirPtr)
	runtime.KeepAlive(&sei)
	if r == 0 {
		if callErr != nil && callErr != syscall.Errno(0) {
			return callErr
		}
		return errors.New("ShellExecuteExW failed")
	}
	if sei.hProcess == 0 {
		return errors.New("ShellExecuteExW did not return process handle")
	}
	hProc := windows.Handle(sei.hProcess)
	defer windows.CloseHandle(hProc)

	ms := uint32(windows.INFINITE)
	if timeout > 0 {
		ms = uint32(timeout.Milliseconds())
	}
	waitRes, waitErr := windows.WaitForSingleObject(hProc, ms)
	if waitErr != nil {
		return fmt.Errorf("wait elevated process: %w", waitErr)
	}
	if waitRes == uint32(windows.WAIT_TIMEOUT) {
		return errors.New("timed out waiting for elevated process")
	}
	var exitCode uint32
	if err := windows.GetExitCodeProcess(hProc, &exitCode); err != nil {
		return fmt.Errorf("read elevated process exit code: %w", err)
	}
	if exitCode != 0 {
		return fmt.Errorf("elevated process exited with code %d", exitCode)
	}
	return nil
}

func buildSetupTaskArgs(userSID string, autoStart bool) string {
	args := []string{
		"--setup-task",
		fmt.Sprintf("--auto-start=%t", autoStart),
	}
	if sid := strings.TrimSpace(userSID); sid != "" {
		args = append(args, "--user-sid="+sid)
	}
	escaped := make([]string, len(args))
	for i, a := range args {
		escaped[i] = syscall.EscapeArg(a)
	}
	return strings.Join(escaped, " ")
}

// RunSetupTaskElevated runs coreExe elevated to register or update \MusicFoxCore and waits for completion.
func RunSetupTaskElevated(coreExe string, autoStart bool) error {
	sid, _ := CurrentUserSID()
	return RunElevatedWait(coreExe, buildSetupTaskArgs(sid, autoStart), "", 30*time.Second)
}

// RunRemoveTaskElevated runs coreExe elevated to delete \MusicFoxCore and waits for completion.
func RunRemoveTaskElevated(coreExe string) error {
	return RunElevatedWait(coreExe, "--remove-task", "", 30*time.Second)
}

func buildSetupAndRelaunchArgs(pid int, dataDir, userSID string, autoStart, reopenUI bool) string {
	args := []string{
		"--setup-task",
		fmt.Sprintf("--auto-start=%t", autoStart),
	}
	if sid := strings.TrimSpace(userSID); sid != "" {
		args = append(args, "--user-sid="+sid)
	}
	args = append(args, "--elevated-relaunch", fmt.Sprintf("--wait-pid=%d", pid))
	if trimmed := strings.TrimSpace(dataDir); trimmed != "" {
		args = append(args, "--data-dir="+trimmed)
	}
	if reopenUI {
		args = append(args, "--reopen-ui")
	}
	escaped := make([]string, len(args))
	for i, a := range args {
		escaped[i] = syscall.EscapeArg(a)
	}
	return strings.Join(escaped, " ")
}

// EnableSilentAdminAndRelaunch prompts UAC once to register \MusicFoxCore and relaunches the running core elevated.
func EnableSilentAdminAndRelaunch(autoStart bool) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	exe, err = filepath.Abs(exe)
	if err != nil {
		return err
	}
	dataDir, _ := config.DataDir()
	sid, _ := CurrentUserSID()
	argStr := buildSetupAndRelaunchArgs(os.Getpid(), dataDir, sid, autoStart, HasMusicFoxUIWindow("MusicFox"))

	verbPtr, err := windows.UTF16PtrFromString("runas")
	if err != nil {
		return err
	}
	filePtr, err := windows.UTF16PtrFromString(exe)
	if err != nil {
		return err
	}
	argPtr, err := windows.UTF16PtrFromString(argStr)
	if err != nil {
		return err
	}
	dirPtr, err := windows.UTF16PtrFromString(filepath.Dir(exe))
	if err != nil {
		return err
	}
	return windows.ShellExecute(0, verbPtr, filePtr, argPtr, dirPtr, windows.SW_SHOWNORMAL)
}
