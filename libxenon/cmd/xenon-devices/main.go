// Command xenon-devices runs next to Headscale and removes a device from a
// network when another device of that network asks.
//
// It joins the networks as a device of its own, so it knows each caller by
// its network address and needs no login. See README.md to set it up.
package main

import (
	"context"
	"flag"
	"log"
	"net/http"
	"os"
	"time"

	"tailscale.com/tsnet"
)

const port = ":8791"

func main() {
	dir := flag.String("dir", "/var/lib/xenon-devices", "where its network keys are kept")
	controlURL := flag.String("control", "https://heyxenon.store", "the Headscale server")
	flag.Parse()

	api := headscale{
		url:    os.Getenv("HEADSCALE_URL"),
		apiKey: os.Getenv("HEADSCALE_API_KEY"),
		client: &http.Client{Timeout: 30 * time.Second},
	}
	if api.url == "" || api.apiKey == "" {
		log.Fatal("set HEADSCALE_URL and HEADSCALE_API_KEY")
	}

	// The first start signs in with TS_AUTHKEY, a key tagged tag:xenon-devices.
	device := &tsnet.Server{Hostname: "xenon-devices", Dir: *dir, ControlURL: *controlURL}
	defer device.Close()
	if _, err := device.Up(context.Background()); err != nil {
		log.Fatal(err)
	}
	whois, err := device.LocalClient()
	if err != nil {
		log.Fatal(err)
	}
	listener, err := device.Listen("tcp", port)
	if err != nil {
		log.Fatal(err)
	}

	s := &server{headscale: api, whois: whois}
	log.Fatal(http.Serve(listener, s.routes()))
}
