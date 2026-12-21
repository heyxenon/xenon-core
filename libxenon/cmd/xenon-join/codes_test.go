package main

import (
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"tailscale.com/tailcfg"
)

func TestACodeWorksOnceAndRunsOut(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := newCodes()
		code, _ := c.make("watch", "watch-id", 6)
		if device, found := c.take(code); !found || device.registration != "watch" {
			t.Fatalf("took %q, %v", device.registration, found)
		}
		if _, found := c.take(code); found {
			t.Error("a code worked twice")
		}

		code, _ = c.make("watch", "watch-id", 6)
		time.Sleep(codeLife + time.Second)
		if _, found := c.take(code); found {
			t.Error("a code worked after it ran out")
		}

		old, _ := c.make("watch", "watch-id", 6)
		renewed, _ := c.make("watch", "watch-id", 6)
		if _, found := c.take(old); found && old != renewed {
			t.Error("a code worked after its device got a new one")
		}
	})
}

func TestCodesHaveTheLengthAsked(t *testing.T) {
	c := newCodes()
	for _, digits := range []int{6, 8} {
		code, _ := c.make("watch-"+strconv.Itoa(digits), "id", digits)
		if len(code) != digits || strings.Trim(code, "0123456789") != "" {
			t.Errorf("asked for %d digits, got %q", digits, code)
		}
	}
}

func TestWrongCodesAreLimited(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newMisses()
		for range networkMisses {
			m.add(1)
		}
		if m.allowed(1) {
			t.Error("a network kept guessing after its wrong codes ran out")
		}
		if !m.allowed(2) {
			t.Error("another network was stopped by one network's wrong codes")
		}
		time.Sleep(time.Hour)
		if !m.allowed(1) {
			t.Error("a network was still stopped an hour later")
		}

		for n := range allMisses {
			m.add(tailcfg.UserID(100 + n)) // one guess each from many accounts
		}
		if m.allowed(3) {
			t.Error("guesses spread over many networks weren't limited")
		}
		time.Sleep(time.Minute)
		if !m.allowed(3) {
			t.Error("everyone was still stopped a minute later")
		}
	})
}
