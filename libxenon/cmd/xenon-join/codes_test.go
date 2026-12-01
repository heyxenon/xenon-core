package main

import (
	"testing"
	"testing/synctest"
	"time"
)

func TestACodeWorksOnceAndRunsOut(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := newCodes()
		code, _ := c.make("watch", "watch-id")
		if device, found := c.take(code); !found || device.registration != "watch" {
			t.Fatalf("took %q, %v", device.registration, found)
		}
		if _, found := c.take(code); found {
			t.Error("a code worked twice")
		}

		code, _ = c.make("watch", "watch-id")
		time.Sleep(codeLife + time.Second)
		if _, found := c.take(code); found {
			t.Error("a code worked after it ran out")
		}

		old, _ := c.make("watch", "watch-id")
		renewed, _ := c.make("watch", "watch-id")
		if _, found := c.take(old); found && old != renewed {
			t.Error("a code worked after its device got a new one")
		}
	})
}
