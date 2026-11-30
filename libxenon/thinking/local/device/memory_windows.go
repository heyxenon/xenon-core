package device

import (
	"syscall"
	"unsafe"
)

// memoryStatus is Windows' MEMORYSTATUSEX.
type memoryStatus struct {
	length, memoryLoad                                 uint32
	totalPhys, availPhys, totalPageFile, availPageFile uint64
	totalVirtual, availVirtual, availExtendedVirtual   uint64
}

var globalMemoryStatusEx = syscall.NewLazyDLL("kernel32.dll").NewProc("GlobalMemoryStatusEx")

// On Windows free memory is what the system says is available now.
func init() {
	memory = func() (free, total int64) {
		m := memoryStatus{}
		m.length = uint32(unsafe.Sizeof(m))
		if ok, _, _ := globalMemoryStatusEx.Call(uintptr(unsafe.Pointer(&m))); ok == 0 {
			return 0, 0
		}
		return int64(m.availPhys), int64(m.totalPhys)
	}
}
