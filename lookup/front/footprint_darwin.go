package front

import (
	"encoding/binary"
	"syscall"
	"unsafe"
)

// footprint is pid's phys_footprint in bytes (proc_pid_rusage,
// RUSAGE_INFO_V2: note 16 §1, the number macOS charges, which falls when
// the Go runtime returns memory; ps RSS does not).
func footprint(pid int) (uint64, bool) {
	const procInfo, pidRusage, infoV2, offset = 336, 9, 2, 72 // SYS_PROC_INFO; ri_phys_footprint
	var buf [512]byte
	_, _, e := syscall.Syscall6(procInfo, pidRusage, uintptr(pid), infoV2, 0, uintptr(unsafe.Pointer(&buf[0])), 0)
	if e != 0 || pid <= 0 {
		return 0, false
	}
	return binary.LittleEndian.Uint64(buf[offset:]), true
}
