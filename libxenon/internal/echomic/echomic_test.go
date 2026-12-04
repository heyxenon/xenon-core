//go:build windows

package echomic

import (
	"testing"
	"time"
)

// The DSP opens on the default mic and speaker and hands over whole pieces
// of sound, as fast as they are heard once it has warmed up.
func TestHears(t *testing.T) {
	pieces := make(chan int, 100)
	stop, err := Open(func(pcm []byte) { pieces <- len(pcm) })
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * time.Second)
	stop()
	close(pieces)
	var got int
	for n := range pieces {
		if n < piece || n%4 != 0 {
			t.Fatalf("a piece of %d bytes", n)
		}
		got += n
	}
	seconds := float64(got) / 4 / rate
	if seconds < 1 || seconds > 2.1 {
		t.Fatalf("%.2f s of sound in 2 s", seconds)
	}
	t.Logf("%.2f s of sound in 2 s", seconds)
}
