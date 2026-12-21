package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"log"
	"os"
	"sync"
	"time"

	"tailscale.com/atomicfile"
	"tailscale.com/tailcfg"

	"github.com/heyxenon/xenon-core/libxenon/network"
)

const (
	mostReport = 256 << 10          // the most bytes one report takes: a long answer and a note
	reportDays = 30                 // how long a report is kept
	purgeEvery = 24 * time.Hour     // how often reports past reportDays go
	reportMode = os.FileMode(0o600) // only the service reads them
)

// reports keeps the answers people reported, one JSON line each, with the
// network they came from, for xenon's people to read; nothing else of a
// chat ever comes here.
type reports struct {
	mu   sync.Mutex
	path string
}

// report is one line of the file.
type report struct {
	Time    time.Time      `json:"time"`
	Network tailcfg.UserID `json:"network"`
	network.Report
}

// keep adds r, from the network of user, to the file.
func (k *reports) keep(user tailcfg.UserID, r network.Report) error {
	line, err := json.Marshal(report{time.Now().UTC(), user, r})
	if err != nil {
		return err
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	file, err := os.OpenFile(k.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, reportMode)
	if err != nil {
		return err
	}
	if _, err := file.Write(append(line, '\n')); err != nil {
		file.Close()
		return err
	}
	return file.Close()
}

// purgeDaily purges now and every purgeEvery.
func (k *reports) purgeDaily() {
	for ; ; time.Sleep(purgeEvery) {
		if err := k.purge(); err != nil {
			log.Printf("purging reports: %v", err)
		}
	}
}

// purge drops the reports past reportDays.
func (k *reports) purge() error {
	return k.drop(func(r report) bool { return time.Since(r.Time) > reportDays*24*time.Hour })
}

// forget drops every report from the network of user, whose account is deleted.
func (k *reports) forget(user tailcfg.UserID) error {
	return k.drop(func(r report) bool { return r.Network == user })
}

// drop rewrites the file without the reports gone says go; a line it can't
// read goes too.
func (k *reports) drop(gone func(report) bool) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	kept, err := os.ReadFile(k.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var left bytes.Buffer
	lines := bufio.NewScanner(bytes.NewReader(kept))
	lines.Buffer(nil, 8*mostReport) // JSON escapes can make a line longer than the report
	for lines.Scan() {
		var r report
		if json.Unmarshal(lines.Bytes(), &r) == nil && !gone(r) {
			left.Write(append(lines.Bytes(), '\n'))
		}
	}
	if err := lines.Err(); err != nil {
		return err
	}
	return atomicfile.WriteFile(k.path, left.Bytes(), reportMode)
}
