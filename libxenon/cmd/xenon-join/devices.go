package main

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"sync"
)

// devices is the DeviceID of each node this service added, by Headscale's
// node ID, kept in a file so a device that joins again is told from another
// device with the same name.
type devices struct {
	path string

	mu     sync.Mutex
	byNode map[string]string
}

// openDevices reads the devices kept at path, or none if it isn't there yet.
func openDevices(path string) (*devices, error) {
	d := &devices{path: path, byNode: map[string]string{}}
	kept, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return d, nil
	}
	if err != nil {
		return nil, err
	}
	return d, json.Unmarshal(kept, &d.byNode)
}

// of is the DeviceID of node, or "" when this service didn't add it.
func (d *devices) of(node string) string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.byNode[node]
}

// add keeps that node is device.
func (d *devices) add(node, device string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.byNode[node] = device
	return d.save()
}

// forget drops node, deleted from Headscale.
func (d *devices) forget(node string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	delete(d.byNode, node)
	return d.save()
}

// save writes every node's DeviceID; the caller holds d.mu.
func (d *devices) save() error {
	kept, err := json.Marshal(d.byNode)
	if err != nil {
		return err
	}
	return os.WriteFile(d.path, kept, 0o600)
}
