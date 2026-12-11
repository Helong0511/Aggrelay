//go:build windows

package resload

import (
	"syscall"
	"unsafe"
)

var (
	modKernel32              = syscall.NewLazyDLL("kernel32.dll")
	modPsapi                 = syscall.NewLazyDLL("psapi.dll")
	modIphlpapi              = syscall.NewLazyDLL("iphlpapi.dll")
	procGetSystemTimes       = modKernel32.NewProc("GetSystemTimes")
	procGetProcessTimes      = modKernel32.NewProc("GetProcessTimes")
	procGlobalMemoryStatusEx = modKernel32.NewProc("GlobalMemoryStatusEx")
	procGetCurrentProcess    = modKernel32.NewProc("GetCurrentProcess")
	procGetProcessIoCounters = modKernel32.NewProc("GetProcessIoCounters")
	procGetProcessMemoryInfo = modPsapi.NewProc("GetProcessMemoryInfo")
	procGetIfTable           = modIphlpapi.NewProc("GetIfTable")
)

type filetime struct {
	lo uint32
	hi uint32
}

func (f filetime) u64() uint64 { return uint64(f.hi)<<32 | uint64(f.lo) }

type memoryStatusEx struct {
	length               uint32
	memoryLoad           uint32
	totalPhys            uint64
	availPhys            uint64
	totalPageFile        uint64
	availPageFile        uint64
	totalVirtual         uint64
	availVirtual         uint64
	availExtendedVirtual uint64
}

type processMemoryCounters struct {
	cb                         uint32
	pageFaultCount             uint32
	peakWorkingSetSize         uintptr
	workingSetSize             uintptr
	quotaPeakPagedPoolUsage    uintptr
	quotaPagedPoolUsage        uintptr
	quotaPeakNonPagedPoolUsage uintptr
	quotaNonPagedPoolUsage     uintptr
	pagefileUsage              uintptr
	peakPagefileUsage          uintptr
}

type ioCounters struct {
	readOps    uint64
	writeOps   uint64
	otherOps   uint64
	readBytes  uint64
	writeBytes uint64
	otherBytes uint64
}

func readHostCounters() (cpuTimes, cpuTimes, diskTimes, netTimes, float64, float64) {
	return readWindowsCPU(), readWindowsProc(), readWindowsDisk(), readWindowsNet(), readWindowsMem(), readWindowsRSS()
}

func readWindowsCPU() cpuTimes {
	var idle, kernel, user filetime
	r, _, _ := procGetSystemTimes.Call(uintptr(unsafe.Pointer(&idle)), uintptr(unsafe.Pointer(&kernel)), uintptr(unsafe.Pointer(&user)))
	if r == 0 {
		return cpuTimes{}
	}
	idleN := idle.u64()
	total := kernel.u64() + user.u64()
	return cpuTimes{idle: idleN, total: total}
}

func readWindowsProc() cpuTimes {
	h, _, _ := procGetCurrentProcess.Call()
	var create, exit, kernel, user filetime
	r, _, _ := procGetProcessTimes.Call(h, uintptr(unsafe.Pointer(&create)), uintptr(unsafe.Pointer(&exit)), uintptr(unsafe.Pointer(&kernel)), uintptr(unsafe.Pointer(&user)))
	if r == 0 {
		return cpuTimes{}
	}
	return cpuTimes{proc: kernel.u64() + user.u64()}
}

func readWindowsMem() float64 {
	var st memoryStatusEx
	st.length = uint32(unsafe.Sizeof(st))
	r, _, _ := procGlobalMemoryStatusEx.Call(uintptr(unsafe.Pointer(&st)))
	if r == 0 {
		return 0
	}
	return clampPercent(float64(st.memoryLoad))
}

func readWindowsRSS() float64 {
	h, _, _ := procGetCurrentProcess.Call()
	var c processMemoryCounters
	c.cb = uint32(unsafe.Sizeof(c))
	r, _, _ := procGetProcessMemoryInfo.Call(h, uintptr(unsafe.Pointer(&c)), uintptr(c.cb))
	if r == 0 {
		return 0
	}
	return float64(c.workingSetSize) / (1024 * 1024)
}

func readWindowsDisk() diskTimes {
	h, _, _ := procGetCurrentProcess.Call()
	var io ioCounters
	r, _, _ := procGetProcessIoCounters.Call(h, uintptr(unsafe.Pointer(&io)))
	if r == 0 {
		return diskTimes{}
	}
	return diskTimes{bytes: io.readBytes + io.writeBytes}
}

func readWindowsNet() netTimes {
	var size uint32
	procGetIfTable.Call(0, uintptr(unsafe.Pointer(&size)), 0)
	if size == 0 {
		return netTimes{}
	}
	buf := make([]byte, size)
	r, _, _ := procGetIfTable.Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)), 0)
	if r != 0 {
		return netTimes{}
	}
	if len(buf) < 4 {
		return netTimes{}
	}
	n := *(*uint32)(unsafe.Pointer(&buf[0]))
	// MIB_IFROW 在 64 位上按 4 字节对齐；按文档字段偏移读取收发字节。
	const rowSize = 860
	var bytes uint64
	offset := 4
	for i := uint32(0); i < n; i++ {
		if offset+rowSize > len(buf) {
			break
		}
		row := buf[offset : offset+rowSize]
		// dwType 偏移 516，IF_TYPE_SOFTWARE_LOOPBACK = 24
		typ := *(*uint32)(unsafe.Pointer(&row[516]))
		if typ != 24 {
			inOctets := *(*uint32)(unsafe.Pointer(&row[552]))
			outOctets := *(*uint32)(unsafe.Pointer(&row[584]))
			bytes += uint64(inOctets) + uint64(outOctets)
		}
		offset += rowSize
	}
	return netTimes{bytes: bytes}
}
