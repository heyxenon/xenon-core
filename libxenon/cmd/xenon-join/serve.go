package main

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"net/url"
	"path"
	"time"

	"github.com/heyxenon/xenon-core/libxenon/internal/asker"
	"github.com/heyxenon/xenon-core/libxenon/network"
	"tailscale.com/client/local"
	"tailscale.com/tailcfg"
	"tailscale.com/types/key"
	"tailscale.com/util/limiter"
)

type server struct {
	headscale headscale
	zitadel   zitadel
	reports   *reports
	whois     *local.Client
	codes     *codes
	asks      *limiter.Limiter[string]         // codes asked for, by the asker's address
	misses    *misses                          // wrong codes typed, as short codes are quick to guess
	reported  *limiter.Limiter[tailcfg.UserID] // reports, by network
}

func newServer(api headscale, signIns zitadel, kept *reports, whois *local.Client) *server {
	return &server{
		headscale: api,
		zitadel:   signIns,
		reports:   kept,
		whois:     whois,
		codes:     newCodes(),
		asks:      &limiter.Limiter[string]{Size: 10_000, Max: 10, RefillInterval: 30 * time.Second},
		misses:    newMisses(),
		reported:  &limiter.Limiter[tailcfg.UserID]{Size: 10_000, Max: 20, RefillInterval: 5 * time.Minute},
	}
}

// waitingRoutes adds what a device waiting to sign in calls, from the
// internet.
func (s *server) waitingRoutes(routes *http.ServeMux) {
	routes.HandleFunc("POST "+network.CodesPath, s.serveCode)
}

// memberRoutes adds what a device already in a network calls, through the
// network.
func (s *server) memberRoutes(routes *http.ServeMux) {
	routes.HandleFunc("POST "+network.AddPath, s.serveAdd)
	routes.HandleFunc("POST "+network.RemovePath, s.serveRemove)
	routes.HandleFunc("POST "+network.DeletePath, s.serveDelete)
	routes.HandleFunc("POST "+network.ReportPath, s.serveReport)
}

// serveCode gives a device waiting at a sign-in link a code to show.
func (s *server) serveCode(w http.ResponseWriter, r *http.Request) {
	if !s.asks.Allow(asker.Of(r)) {
		http.Error(w, "Too many codes asked for. Try again later.", http.StatusTooManyRequests)
		return
	}
	var asked network.CodeAsk
	err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&asked)
	registration, found := registrationIn(asked.Link)
	if err != nil || !found || asked.Device == "" {
		http.Error(w, "Send the sign-in link and the device's ID.", http.StatusBadRequest)
		return
	}
	digits := 6 // what devices sending no length can show
	if asked.Digits == network.CodeDigits {
		digits = network.CodeDigits
	}
	code, err := s.codes.make(registration, asked.Device, digits)
	if err != nil {
		http.Error(w, "Too many codes waiting. Try again later.", http.StatusServiceUnavailable)
		return
	}
	_ = json.NewEncoder(w).Encode(network.Code{Code: code, Minutes: int(codeLife / time.Minute)})
}

// serveAdd adds the device waiting with the code typed to the caller's
// network.
func (s *server) serveAdd(w http.ResponseWriter, r *http.Request) {
	caller, err := s.whois.WhoIs(r.Context(), r.RemoteAddr)
	if err != nil || caller.Node.IsTagged() {
		http.Error(w, "Only a device in a network can add one.", http.StatusForbidden)
		return
	}
	user := caller.Node.User
	if !s.misses.allowed(user) {
		http.Error(w, "Too many wrong codes. Try again later.", http.StatusTooManyRequests)
		return
	}
	var typed network.CodeTyped
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&typed); err != nil {
		http.Error(w, "Send the code.", http.StatusBadRequest)
		return
	}
	device, found := s.codes.take(typed.Code)
	if !found {
		s.misses.add(user)
		log.Printf("user %d typed a code no device waits with", user)
		http.Error(w, "No device is waiting with that code.", http.StatusNotFound)
		return
	}
	if err := s.headscale.register(r.Context(), user, device); err != nil {
		log.Print(err)
		s.codes.giveBack(typed.Code, device) // so the person can just try again
		http.Error(w, "The network's server couldn't add it now.", http.StatusBadGateway)
		return
	}
	log.Printf("added a device to user %d's network", user)
	w.WriteHeader(http.StatusNoContent)
}

// serveRemove deletes another device of the caller's network, such as a
// lost phone.
func (s *server) serveRemove(w http.ResponseWriter, r *http.Request) {
	caller, err := s.whois.WhoIs(r.Context(), r.RemoteAddr)
	if err != nil || caller.Node.IsTagged() {
		http.Error(w, "Only a device in a network can remove one.", http.StatusForbidden)
		return
	}
	var asked network.RemoveAsk
	err = json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&asked)
	if err != nil || asked.Device == "" {
		http.Error(w, "Send the device's name.", http.StatusBadRequest)
		return
	}
	err = s.headscale.remove(r.Context(), caller.Node.User, asked.Device, caller.Node.Key)
	switch {
	case errors.Is(err, errNoSuchDevice):
		http.Error(w, "No device of your network has that name.", http.StatusNotFound)
	case errors.Is(err, errCaller):
		http.Error(w, "To remove this device, leave the network on it.", http.StatusBadRequest)
	case err != nil:
		log.Print(err)
		http.Error(w, "The network's server couldn't remove it now.", http.StatusBadGateway)
	default:
		log.Printf("removed a device from user %d's network", caller.Node.User)
		w.WriteHeader(http.StatusNoContent)
	}
}

// serveDelete deletes the caller's own network for good: every device of
// it and the person's account. Each device then hears it was removed.
func (s *server) serveDelete(w http.ResponseWriter, r *http.Request) {
	caller, err := s.whois.WhoIs(r.Context(), r.RemoteAddr)
	if err != nil || caller.Node.IsTagged() {
		http.Error(w, "Only a device in a network can delete it.", http.StatusForbidden)
		return
	}
	if !s.zitadel.set() {
		log.Print("refused to delete a network: ZITADEL_URL and ZITADEL_TOKEN aren't set")
		http.Error(w, "The network's server can't delete accounts now.", http.StatusServiceUnavailable)
		return
	}
	if err := s.deleteNetwork(r.Context(), caller.Node.User, caller.Node.Key); err != nil {
		log.Print(err)
		http.Error(w, "The network's server couldn't delete it now.", http.StatusBadGateway)
		return
	}
	if err := s.reports.forget(caller.Node.User); err != nil {
		log.Printf("forgetting the reports of user %d: %v", caller.Node.User, err)
	}
	log.Printf("deleted user %d and their network", caller.Node.User)
	w.WriteHeader(http.StatusNoContent)
}

// deleteNetwork deletes the person's sign-in first, then the network: once
// the caller's device is gone, nothing can ask again if a step fails.
func (s *server) deleteNetwork(ctx context.Context, network tailcfg.UserID, caller key.NodePublic) error {
	person, err := s.headscale.account(ctx, network)
	if err != nil {
		return err
	}
	if person.ProviderID != "" {
		if err := s.zitadel.deleteUser(ctx, person.ProviderID); err != nil {
			return err
		}
	}
	return s.headscale.deleteNetwork(ctx, network, person.Name, caller)
}

// serveReport keeps an answer a person reported, with their note, for
// xenon's people to read and answer.
func (s *server) serveReport(w http.ResponseWriter, r *http.Request) {
	caller, err := s.whois.WhoIs(r.Context(), r.RemoteAddr)
	if err != nil || caller.Node.IsTagged() {
		http.Error(w, "Only a device in a network can report an answer.", http.StatusForbidden)
		return
	}
	if !s.reported.Allow(caller.Node.User) {
		http.Error(w, "Too many reports; try again later.", http.StatusTooManyRequests)
		return
	}
	var report network.Report
	err = json.NewDecoder(http.MaxBytesReader(w, r.Body, mostReport)).Decode(&report)
	if err != nil || report.Answer == "" {
		http.Error(w, "Send the answer.", http.StatusBadRequest)
		return
	}
	if err := s.reports.keep(caller.Node.User, report); err != nil {
		log.Print(err)
		http.Error(w, "The server couldn't keep the report now.", http.StatusInternalServerError)
		return
	}
	log.Printf("kept a report from user %d", caller.Node.User)
	w.WriteHeader(http.StatusNoContent)
}

// registrationIn is the sign-in a link is for, its last part, e.g.
// hskey-authreq-… in https://heyxenon.store/register/hskey-authreq-….
func registrationIn(link string) (string, bool) {
	parsed, err := url.Parse(link)
	if err != nil {
		return "", false
	}
	registration := path.Base(parsed.Path)
	return registration, registration != "." && registration != "/"
}
