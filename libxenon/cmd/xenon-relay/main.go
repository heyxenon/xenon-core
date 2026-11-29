// Command xenon-relay runs next to Headscale and carries the network
// connections of a device that can open none itself, such as an Apple Watch,
// which only lets apps make HTTPS requests: its connections to Headscale,
// which is the DERP server too, as streams of bytes over HTTPS. It only pipes
// bytes the device encrypts end to end, and only to that server. See
// README.md to set it up.
package main

import (
	"flag"
	"log"
	"net"
	"net/http"
	"time"
)

func main() {
	control := flag.String("control", "https://heyxenon.store", "the Headscale server, whose DERP server is its own")
	listen := flag.String("listen", "127.0.0.1:8794", "where the web server in front sends devices")
	flag.Parse()

	allowed, err := newAllowed(*control, net.DefaultResolver.LookupHost)
	if err != nil {
		log.Fatal(err)
	}
	dialer := &net.Dialer{Timeout: 10 * time.Second}
	s := newServer(allowed, dialer.DialContext)
	go s.closeIdle()
	routes := http.NewServeMux()
	s.Routes(routes)
	server := &http.Server{
		Addr:              *listen,
		Handler:           routes,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      longestWait + 15*time.Second, // a poll waits, and so does an open
		IdleTimeout:       2 * time.Minute,
	}
	log.Fatal(server.ListenAndServe())
}
