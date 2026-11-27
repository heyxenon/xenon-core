package main

import (
	"encoding/json"
	"log"
	"net/http"
	"strconv"

	"tailscale.com/client/local"
)

type server struct {
	headscale headscale
	whois     *local.Client
}

func (s *server) routes() *http.ServeMux {
	routes := http.NewServeMux()
	routes.HandleFunc("POST /remove", s.remove)
	return routes
}

// remove deletes another device of the caller's own network.
func (s *server) remove(w http.ResponseWriter, r *http.Request) {
	caller, err := s.whois.WhoIs(r.Context(), r.RemoteAddr)
	if err != nil {
		http.Error(w, "Only a device in a network can ask this.", http.StatusForbidden)
		return
	}
	var request struct {
		Device string `json:"device"`
	}
	err = json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&request)
	if err != nil || request.Device == "" {
		http.Error(w, "Say which device to remove.", http.StatusBadRequest)
		return
	}

	network := strconv.FormatInt(int64(caller.Node.User), 10)
	device, err := s.headscale.findNode(r.Context(), network, request.Device)
	if err != nil {
		serverFailed(w, err)
		return
	}
	if device == nil {
		http.Error(w, "There is no device called "+request.Device+" in your network.", http.StatusNotFound)
		return
	}
	if device.NodeKey == caller.Node.Key.String() {
		http.Error(w, "To remove this device, leave the network on it.", http.StatusBadRequest)
		return
	}
	if err := s.headscale.deleteNode(r.Context(), device.ID); err != nil {
		serverFailed(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// serverFailed logs what went wrong with Headscale; the device can't fix it,
// so it only hears that the server failed.
func serverFailed(w http.ResponseWriter, err error) {
	log.Print(err)
	http.Error(w, "The network's server couldn't do that now. Try again later.", http.StatusBadGateway)
}
