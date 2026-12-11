//go:build windows

package backend

import (
	"fmt"
	"syscall"
	"unsafe"
)

// The Job Object API is called through kernel32 directly. It is four calls
// once at startup, and the alternative is a module-wide dependency for them.
var (
	kernel32                     = syscall.NewLazyDLL("kernel32.dll")
	procCreateJobObjectW         = kernel32.NewProc("CreateJobObjectW")
	procSetInformationJobObject  = kernel32.NewProc("SetInformationJobObject")
	procAssignProcessToJobObject = kernel32.NewProc("AssignProcessToJobObject")
	procGetCurrentProcess        = kernel32.NewProc("GetCurrentProcess")
)

const (
	jobObjectLimitKillOnJobClose = 0x00002000
	// jobObjectExtendedLimitInformationClass is JobObjectExtendedLimitInformation,
	// the information class that carries LimitFlags.
	jobObjectExtendedLimitInformationClass = 9
)

// jobObjectBasicLimitInformation is JOBOBJECT_BASIC_LIMIT_INFORMATION. Its
// layout is the Win32 one, field for field: the kernel reads this memory.
type jobObjectBasicLimitInformation struct {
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

// ioCounters is IO_COUNTERS; the job reads it but this code never sets it.
type ioCounters struct {
	ReadOperationCount  uint64
	WriteOperationCount uint64
	OtherOperationCount uint64
	ReadTransferCount   uint64
	WriteTransferCount  uint64
	OtherTransferCount  uint64
}

// jobObjectExtendedLimitInformation is JOBOBJECT_EXTENDED_LIMIT_INFORMATION.
type jobObjectExtendedLimitInformation struct {
	BasicLimitInformation jobObjectBasicLimitInformation
	IoInfo                ioCounters
	ProcessMemoryLimit    uintptr
	JobMemoryLimit        uintptr
	PeakProcessMemoryUsed uintptr
	PeakJobMemoryUsed     uintptr
}

// SetupTreeCleanup puts this process, and so every llama-server it spawns, in
// a job that kills its members when the job handle closes. When the hub exits
// for any reason — a panic, a kill, a closed console — Windows closes the
// handle with the process and the job takes the servers down; nothing else
// reaches a grandchild that outlived the hub and holds VRAM and a port.
//
// It is called once at startup. A process already inside a job with no nested
// jobs allowed (some CI runners) makes it return an error, which the caller
// logs and continues past: the hub runs, it just loses that guarantee.
func SetupTreeCleanup() error {
	h, _, err := procCreateJobObjectW.Call(0, 0)
	if h == 0 {
		return fmt.Errorf("CreateJobObject: %w", err)
	}
	// The handle is deliberately never closed. Closing it is what kills the
	// job's processes, and the one moment that must happen is this process
	// exiting, which closes it for us.
	info := jobObjectExtendedLimitInformation{}
	info.BasicLimitInformation.LimitFlags = jobObjectLimitKillOnJobClose
	if ok, _, err := procSetInformationJobObject.Call(h, jobObjectExtendedLimitInformationClass, uintptr(unsafe.Pointer(&info)), unsafe.Sizeof(info)); ok == 0 {
		return fmt.Errorf("SetInformationJobObject: %w", err)
	}
	self, _, err := procGetCurrentProcess.Call()
	if self == 0 {
		return fmt.Errorf("GetCurrentProcess: %w", err)
	}
	if ok, _, err := procAssignProcessToJobObject.Call(h, self); ok == 0 {
		return fmt.Errorf("AssignProcessToJobObject: %w", err)
	}
	return nil
}
