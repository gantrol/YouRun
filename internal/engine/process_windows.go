package engine

import (
	"commandmanager.local/core/internal/processcontrol"
	"errors"
	"golang.org/x/sys/windows"
	"os"
	"os/exec"
	"syscall"
	"time"
	"unsafe"
)

func replaceFile(from, to string) error {
	a, e := windows.UTF16PtrFromString(from)
	if e != nil {
		return e
	}
	b, e := windows.UTF16PtrFromString(to)
	if e != nil {
		return e
	}
	// Older controllers may briefly read without FILE_SHARE_DELETE. Retain
	// the complete temporary snapshot and retry that transient obstruction.
	deadline := time.Now().Add(2 * time.Second)
	for {
		err := windows.MoveFileEx(a, b, windows.MOVEFILE_REPLACE_EXISTING|windows.MOVEFILE_WRITE_THROUGH)
		if err == nil || (!errors.Is(err, windows.ERROR_SHARING_VIOLATION) && !errors.Is(err, windows.ERROR_ACCESS_DENIED)) || time.Now().After(deadline) {
			return err
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func openSnapshot(path string) (*os.File, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	// Reading an immutable snapshot must not prevent its writer from
	// atomically publishing the next state, including an older helper.
	handle, err := windows.CreateFile(name, windows.GENERIC_READ,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	return os.NewFile(uintptr(handle), path), nil
}
func prepareDetached(cmd *exec.Cmd) {
	flags := uint32(windows.DETACHED_PROCESS | windows.CREATE_NEW_PROCESS_GROUP)
	if _, mode := CanLaunchDetached(); mode != "nestedJobFallback" {
		flags |= windows.CREATE_BREAKAWAY_FROM_JOB
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: flags}
}

func prepareDetachedFallback(cmd *exec.Cmd, startErr error) bool {
	if cmd.SysProcAttr == nil || cmd.SysProcAttr.CreationFlags&windows.CREATE_BREAKAWAY_FROM_JOB == 0 {
		return false
	}
	if !errors.Is(startErr, windows.ERROR_ACCESS_DENIED) {
		return false
	}
	cmd.SysProcAttr.CreationFlags &^= windows.CREATE_BREAKAWAY_FROM_JOB
	return true
}

func prepareHidden(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
}

// CanLaunchDetached reports whether the current process can spawn a worker and
// whether it uses full job breakaway or Windows nested job fallback.
func CanLaunchDetached() (bool, string) {
	var inJob int32
	isInJob := windows.NewLazySystemDLL("kernel32.dll").NewProc("IsProcessInJob")
	r1, _, _ := isInJob.Call(uintptr(windows.CurrentProcess()), 0, uintptr(unsafe.Pointer(&inJob)))
	if r1 == 0 || inJob == 0 {
		return true, "notInJob"
	}
	var info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	err := windows.QueryInformationJobObject(
		0,
		windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)),
		uint32(unsafe.Sizeof(info)),
		nil,
	)
	if err != nil {
		return true, "inJobUnknownLimits"
	}
	const breakawayFlags = windows.JOB_OBJECT_LIMIT_BREAKAWAY_OK | windows.JOB_OBJECT_LIMIT_SILENT_BREAKAWAY_OK
	if info.BasicLimitInformation.LimitFlags&breakawayFlags == 0 {
		return true, "nestedJobFallback"
	}
	return true, "breakawayPermitted"
}

type processGroup struct {
	job        windows.Handle
	pid        int
	rootHandle windows.Handle
}

func (g *processGroup) stop() error { return windows.TerminateJobObject(g.job, 1) }
func (g *processGroup) close()      { windows.CloseHandle(g.job) }

// Ownership can be lost while the command's Job survives its executor.
func lostRunActive(state executionState) (bool, error) {
	if state.GroupName != "" {
		job, err := processcontrol.OpenRunJob(state.GroupName)
		if errors.Is(err, windows.ERROR_FILE_NOT_FOUND) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		group := processGroup{job: job}
		defer group.close()
		return group.alive()
	}
	if state.Run.PID <= 0 {
		return false, nil
	}
	root, err := processcontrol.Observe(state.Run.PID)
	if err != nil {
		if err.Error() == "processGone" {
			return false, nil
		}
		return false, err
	}
	// Older records lack a creation time. A live PID is inconclusive.
	if state.ProcessIdentity == "" {
		return false, errors.New("updateStoreOccupancyUnknown")
	}
	return root.StartedAt == state.ProcessIdentity, nil
}

var ignoreWorkerConsoleSignal = syscall.NewCallback(func(uint32) uintptr { return 1 })

func (g *processGroup) graceful() error {
	if g.pid <= 0 || g.rootHandle == 0 {
		return errors.New("processGracefulUnsupported")
	}
	if status, err := windows.WaitForSingleObject(g.rootHandle, 0); err != nil || status != uint32(windows.WAIT_TIMEOUT) {
		return errors.New("processGracefulUnsupported")
	}
	// ExecuteRun runs in its own detached helper. Newly launched commands have
	// a private hidden console, so the break cannot reach unrelated terminals.
	kernel := windows.NewLazySystemDLL("kernel32.dll")
	if ok, _, _ := kernel.NewProc("AttachConsole").Call(uintptr(g.pid)); ok != 0 {
		defer kernel.NewProc("FreeConsole").Call()
		if ok, _, _ := kernel.NewProc("SetConsoleCtrlHandler").Call(ignoreWorkerConsoleSignal, 1); ok == 0 {
			return errors.New("processGracefulUnsupported")
		}
		// An explicitly broken-away descendant may still share this console.
		// Do not broadcast unless every other attached process is in our Job.
		pids := make([]uint32, 4096)
		count, _, _ := kernel.NewProc("GetConsoleProcessList").Call(uintptr(unsafe.Pointer(&pids[0])), uintptr(len(pids)))
		if count == 0 || count > uintptr(len(pids)) {
			return errors.New("processGracefulUnsupported")
		}
		for _, pid := range pids[:count] {
			if int(pid) == os.Getpid() {
				continue
			}
			h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
			if err != nil {
				return errors.New("processGracefulUnsupported")
			}
			var member int32
			ok, _, _ := kernel.NewProc("IsProcessInJob").Call(uintptr(h), uintptr(g.job), uintptr(unsafe.Pointer(&member)))
			windows.CloseHandle(h)
			if ok == 0 || member == 0 {
				return errors.New("processGracefulUnsupported")
			}
		}
		if ok, _, _ := kernel.NewProc("GenerateConsoleCtrlEvent").Call(windows.CTRL_BREAK_EVENT, 0); ok != 0 {
			return nil
		}
	}
	target, err := processcontrol.Observe(g.pid)
	if err != nil {
		return err
	}
	return processcontrol.RequestGraceful([]processcontrol.Target{target})
}

func groupContains(state executionState, target processcontrol.Target) bool {
	members, err := processcontrol.JobMembers(state.GroupName)
	if err != nil {
		return false
	}
	for _, member := range members {
		if member.PID == target.PID && member.StartedAt == target.StartedAt {
			return true
		}
	}
	return false
}
func (g *processGroup) alive() (bool, error) {
	var info struct {
		TotalUserTime, TotalKernelTime, ThisPeriodTotalUserTime, ThisPeriodTotalKernelTime int64
		TotalPageFaultCount, TotalProcesses, ActiveProcesses, TotalTerminatedProcesses     uint32
	}
	err := windows.QueryInformationJobObject(g.job, windows.JobObjectBasicAccountingInformation, uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)), nil)
	return info.ActiveProcesses > 0, err
}
