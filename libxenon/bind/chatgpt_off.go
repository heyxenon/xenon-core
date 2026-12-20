//go:build no_chatgpt

package bind

// accountsLeftOut are the sign-in accounts this build leaves out: the
// no_chatgpt tag removes ChatGPT sign-in fast, should its terms need it.
var accountsLeftOut = []string{"chatgpt"}
