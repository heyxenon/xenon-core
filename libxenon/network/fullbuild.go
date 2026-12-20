//go:build !store

package network

// Store is true in a store build, which never acts on its own device itself; another device may, as its keyboard.
const Store = false
