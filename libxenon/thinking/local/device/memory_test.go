package device

import (
	"slices"
	"testing"
)

// phone is xenon.jsonc's "device", as the tests count on it.
var phone = Config{MarginMB: 256, NPURoomMB: 1024, BackgroundCores: 3}

func TestFit(t *testing.T) {
	const files = 484<<20 + 195<<20
	defer func(m func() (int64, int64)) { memory = m }(memory)
	for _, c := range []struct {
		free, total int64
		cpu         bool
		want        []string
		err         error
	}{
		{3233 << 20, 7680 << 20, true, []string{"--fit-target", "5382"}, nil},
		{1717 << 20, 5632 << 20, true, []string{"--fit-target", "4850"}, nil},
		{500 << 20, 5632 << 20, true, []string{"--fit-target", "6067"}, nil},
		{1982 << 20, 2957 << 20, true, []string{"--fit-target", "1910"}, nil},
		{700 << 20, 800 << 20, true, nil, errNoRoom},
		{3233 << 20, 7680 << 20, false, nil, nil},
		{0, 0, true, nil, nil},
	} {
		memory = func() (int64, int64) { return c.free, c.total }
		if got, _, err := Fit(phone, files, c.cpu); !slices.Equal(got, c.want) || err != c.err {
			t.Errorf("fit with %d of %d MiB free = %v, %v; want %v, %v", c.free>>20, c.total>>20, got, err, c.want, c.err)
		}
	}
	memory = func() (int64, int64) { return 3233 << 20, 7680 << 20 }
	if _, env, _ := Fit(phone, files, false); !slices.Equal(env, []string{"GGML_HEXAGON_MBUF=,,2209M"}) {
		t.Errorf("the NPU is told %v", env)
	}
	if _, env, _ := Fit(phone, files, true); env != nil {
		t.Errorf("the CPU alone is given %v", env)
	}
	if free, total := meminfo(); free > total {
		t.Errorf("meminfo says %d free of %d", free, total)
	}
}

// Memory still coming back from a llama-server that just ended is waited for.
func TestFitWaitsForMemory(t *testing.T) {
	defer func(m func() (int64, int64)) { memory = m }(memory)
	reads := []int64{3300 << 20, 6700 << 20, 6700 << 20}
	memory = func() (int64, int64) {
		free := reads[0]
		if len(reads) > 1 {
			reads = reads[1:]
		}
		return free, 11 << 30
	}
	if _, env, _ := Fit(phone, 0, false); !slices.Equal(env, []string{"GGML_HEXAGON_MBUF=,,5676M"}) {
		t.Errorf("the NPU is told %v, want the memory once it came back", env)
	}
}
