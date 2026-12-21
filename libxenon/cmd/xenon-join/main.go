// Command xenon-join runs next to Headscale and adds a device that has no
// browser, such as a watch, to a network: the device shows a code, and the
// person types it on a device already in their network. A device in a
// network can also remove another device of it, or delete the network and
// the person's account. See README.md to set it up.
package main

import (
	"context"
	"flag"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"tailscale.com/envknob"
	"tailscale.com/tsnet"
	"tailscale.com/types/logger"
)

const memberPort = ":8791"

func main() {
	dir := flag.String("dir", "/var/lib/xenon-join", "where its network keys are kept")
	control := flag.String("control", "https://heyxenon.store", "the Headscale server")
	listen := flag.String("listen", "127.0.0.1:8792", "where the web server in front sends devices asking for a code")
	flag.Parse()

	devices, err := openDevices(filepath.Join(*dir, "devices.json"))
	if err != nil {
		log.Fatal(err)
	}
	api := headscale{
		url:     os.Getenv("HEADSCALE_URL"),
		key:     os.Getenv("HEADSCALE_API_KEY"),
		client:  &http.Client{Timeout: 30 * time.Second},
		devices: devices,
	}
	if api.url == "" || api.key == "" {
		log.Fatal("set HEADSCALE_URL and HEADSCALE_API_KEY")
	}
	signIns := zitadel{url: os.Getenv("ZITADEL_URL"), token: os.Getenv("ZITADEL_TOKEN"), client: api.client}
	if !signIns.set() {
		log.Print("ZITADEL_URL and ZITADEL_TOKEN aren't set, so no account can be deleted")
	}

	envknob.SetNoLogsNoSupport() // don't upload logs to Tailscale Inc
	// The first start signs in with TS_AUTHKEY, a key tagged tag:xenon-join.
	node := &tsnet.Server{Hostname: "xenon-join", Dir: *dir, ControlURL: *control, Logf: logger.Discard}
	if _, err := node.Up(context.Background()); err != nil {
		log.Fatal(err)
	}
	whois, err := node.LocalClient()
	if err != nil {
		log.Fatal(err)
	}
	inside, err := node.Listen("tcp", memberPort)
	if err != nil {
		log.Fatal(err)
	}
	outside, err := net.Listen("tcp", *listen)
	if err != nil {
		log.Fatal(err)
	}

	kept := &reports{path: filepath.Join(*dir, "reports.jsonl")}
	go kept.purgeDaily()
	s := newServer(api, signIns, kept, whois)
	waiting, members := http.NewServeMux(), http.NewServeMux()
	s.waitingRoutes(waiting)
	s.memberRoutes(members)
	// Timeouts, so slow connections can't hold the server open. Adding or
	// deleting waits on Headscale and Zitadel, so members get longer to answer.
	go func() { log.Fatal(serve(outside, waiting, 15*time.Second)) }()
	log.Fatal(serve(inside, members, 2*time.Minute))
}

func serve(listener net.Listener, routes http.Handler, answer time.Duration) error {
	server := &http.Server{
		Handler:           routes,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      answer,
		IdleTimeout:       time.Minute,
	}
	return server.Serve(listener)
}
