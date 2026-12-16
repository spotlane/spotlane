//go:build windows

package agent

import (
	"errors"
	"fmt"
	"os/exec"
	"syscall"
	"unsafe"
)

const (
	createSuspended        = 0x00000004
	createNewProcessGroup  = 0x00000200
	processTerminate       = 0x0001
	processSetQuota        = 0x0100
	threadSuspendResume    = 0x0002
	snapThread             = 0x00000004
	ctrlBreakEvent         = 1
	jobObjectExtendedLimit = 9
	jobLimitKillOnClose    = 0x00002000
	resumeThreadFailed     = 0xffffffff
	killedExitCode         = 1
)

var (
	kernel32               = syscall.NewLazyDLL("kernel32.dll")
	procCreateJobObject    = kernel32.NewProc("CreateJobObjectW")
	procSetInformationJob  = kernel32.NewProc("SetInformationJobObject")
	procAssignProcessToJob = kernel32.NewProc("AssignProcessToJobObject")
	procTerminateJobObject = kernel32.NewProc("TerminateJobObject")
	procGenerateCtrlEvent  = kernel32.NewProc("GenerateConsoleCtrlEvent")
	procThread32First      = kernel32.NewProc("Thread32First")
	procThread32Next       = kernel32.NewProc("Thread32Next")
	procOpenThread         = kernel32.NewProc("OpenThread")
	procResumeThread       = kernel32.NewProc("ResumeThread")
	errProcessHasNoThread  = errors.New("agent: suspended runner process has no thread")
)

type threadEntry32 struct {
	Size           uint32
	Usage          uint32
	ThreadID       uint32
	OwnerProcessID uint32
	BasePri        int32
	DeltaPri       int32
	Flags          uint32
}

type jobBasicLimits struct {
	PerProcessUserTimeLimit int64
	PerJobUserTimeLimit     int64
	LimitFlags              uint32
	MinimumWorkingSetSize   uintptr
	MaximumWorkingSetSize   uintptr
	ActiveProcessLimit      uint32
	Affinity                uintptr
	PriorityClass           uint32
	SchedulingClass         uint32
}

type ioCounters struct {
	ReadOperationCount  uint64
	WriteOperationCount uint64
	OtherOperationCount uint64
	ReadTransferCount   uint64
	WriteTransferCount  uint64
	OtherTransferCount  uint64
}

type jobExtendedLimits struct {
	BasicLimitInformation jobBasicLimits
	IoInfo                ioCounters
	ProcessMemoryLimit    uintptr
	JobMemoryLimit        uintptr
	PeakProcessMemoryUsed uintptr
	PeakJobMemoryUsed     uintptr
}

type processGroup struct {
	cmd *exec.Cmd
	job syscall.Handle
}

func newProcessGroup(cmd *exec.Cmd) (*processGroup, error) {
	h, _, err := procCreateJobObject.Call(0, 0)
	if h == 0 {
		return nil, fmt.Errorf("agent: create job object: %w", err)
	}
	g := &processGroup{cmd: cmd, job: syscall.Handle(h)}
	var lim jobExtendedLimits
	lim.BasicLimitInformation.LimitFlags = jobLimitKillOnClose
	if r, _, err := procSetInformationJob.Call(h, jobObjectExtendedLimit, uintptr(unsafe.Pointer(&lim)), unsafe.Sizeof(lim)); r == 0 {
		g.close()
		return nil, fmt.Errorf("agent: configure job object: %w", err)
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createSuspended | createNewProcessGroup}
	return g, nil
}

func (g *processGroup) start() error {
	if err := g.cmd.Start(); err != nil {
		return err
	}
	err := g.assign()
	if err == nil {
		err = resumeProcess(uint32(g.cmd.Process.Pid))
	}
	if err != nil {
		_ = g.cmd.Process.Kill()
		_ = g.cmd.Wait()
	}
	return err
}

func (g *processGroup) assign() error {
	p, err := syscall.OpenProcess(processSetQuota|processTerminate, false, uint32(g.cmd.Process.Pid))
	if err != nil {
		return fmt.Errorf("agent: open runner process: %w", err)
	}
	defer func() { _ = syscall.CloseHandle(p) }()
	if r, _, err := procAssignProcessToJob.Call(uintptr(g.job), uintptr(p)); r == 0 {
		return fmt.Errorf("agent: assign runner to job object: %w", err)
	}
	return nil
}

func resumeProcess(pid uint32) error {
	snap, err := syscall.CreateToolhelp32Snapshot(snapThread, 0)
	if err != nil {
		return fmt.Errorf("agent: snapshot threads: %w", err)
	}
	defer func() { _ = syscall.CloseHandle(snap) }()
	te := threadEntry32{Size: uint32(unsafe.Sizeof(threadEntry32{}))}
	resumed := false
	for r, _, _ := procThread32First.Call(uintptr(snap), uintptr(unsafe.Pointer(&te))); r != 0; r, _, _ = procThread32Next.Call(uintptr(snap), uintptr(unsafe.Pointer(&te))) {
		if te.OwnerProcessID != pid {
			continue
		}
		h, _, err := procOpenThread.Call(threadSuspendResume, 0, uintptr(te.ThreadID))
		if h == 0 {
			return fmt.Errorf("agent: open runner thread: %w", err)
		}
		n, _, err := procResumeThread.Call(h)
		_ = syscall.CloseHandle(syscall.Handle(h))
		if uint32(n) == resumeThreadFailed {
			return fmt.Errorf("agent: resume runner thread: %w", err)
		}
		resumed = true
	}
	if !resumed {
		return errProcessHasNoThread
	}
	return nil
}

func (g *processGroup) terminate() {
	if r, _, _ := procGenerateCtrlEvent.Call(ctrlBreakEvent, uintptr(g.cmd.Process.Pid)); r == 0 {
		g.kill()
	}
}

func (g *processGroup) kill() { _, _, _ = procTerminateJobObject.Call(uintptr(g.job), killedExitCode) }

func (g *processGroup) close() { _ = syscall.CloseHandle(g.job) }
