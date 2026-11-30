package device

// #include <os/proc.h>
// #include <unistd.h>
import "C"

// On iOS llama-server runs inside the app, so free memory is what the app
// may still use before iOS closes it.
func init() {
	memory = func() (free, total int64) {
		return int64(C.os_proc_available_memory()), int64(C.sysconf(C._SC_PHYS_PAGES)) * int64(C.sysconf(C._SC_PAGESIZE))
	}
}
