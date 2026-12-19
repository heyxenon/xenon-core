//go:build !store

package network

// Store is true in a store build, whose own agent never acts on the device it runs on.
const Store = false
