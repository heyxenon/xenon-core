//go:build store

package bind

// Store marks a library built for the stores; an app's store build refers to
// it, so it can't link a full library by mistake.
const Store = true
