// Package asker finds who called xenon's servers through the web server in
// front of them.
package asker

import (
	"net"
	"net/http"
	"strings"
)

// Of is the address of whoever asked: the web server in front adds it last
// to X-Forwarded-For. It trusts that only behind the proxy, which everyone
// comes in through.
func Of(r *http.Request) string {
	forwarded := r.Header.Values("X-Forwarded-For")
	if len(forwarded) == 0 {
		host, _, _ := net.SplitHostPort(r.RemoteAddr)
		return host
	}
	last := forwarded[len(forwarded)-1]
	return strings.TrimSpace(last[strings.LastIndex(last, ",")+1:])
}
