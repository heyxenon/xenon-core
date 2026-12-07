package device

import (
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
)

func TestThreads(t *testing.T) {
	for _, c := range []struct {
		phone, capacities string
		want              int
	}{
		{"S26", "741 741 741 741 741 741 1024 1024", 3},
		{"Tab", "261 261 261 261 805 805 805 1024", 3},
		{"A33", "252 252 252 252 252 252 1024 1024", 2},
		{"Pixel 10", "207 207 824 824 824 824 824 1024", 3},
		{"no capacity", "", 3},
	} {
		sys := fstest.MapFS{"proc/self/status": {Data: []byte("Name:\tx\nCpus_allowed_list:\t0-7\nMems_allowed:\t1\n")}}
		for cpu, capacity := range strings.Fields(c.capacities) {
			sys["sys/devices/system/cpu/cpu"+strconv.Itoa(cpu)+"/cpu_capacity"] = &fstest.MapFile{Data: []byte(capacity + "\n")}
		}
		if got := Threads(phone, sys); got != c.want {
			t.Errorf("threads on the %s = %d, want %d", c.phone, got, c.want)
		}
	}
}
