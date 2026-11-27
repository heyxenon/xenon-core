package providers

import (
	"context"
	_ "embed"
	"html/template"
	"net"
	"net/http"
	"net/url"
	"time"
)

// pageWait is how long the browser's page waits to say how the sign-in went.
const pageWait = 20 * time.Second

//go:embed back.html
var backHTML string

// backPage says how the sign-in went: through, failed, or still unknown
// after pageWait.
var backPage = template.Must(template.New("back").Parse(backHTML))

// callback is where the browser comes back to xenon: it hands the sign-in
// its answer, then shows how the sign-in went.
type callback struct {
	answers chan url.Values
	ended   chan struct{} // closed once the sign-in went through or failed
	ok      bool          // whether it went through, once ended is closed
}

// serveCallback serves the browser's way back at path on listener.
func serveCallback(listener net.Listener, path string) (*callback, *http.Server) {
	back := &callback{answers: make(chan url.Values, 1), ended: make(chan struct{})}
	routes := http.NewServeMux()
	routes.Handle("GET "+path, back)
	server := &http.Server{Handler: routes}
	go server.Serve(listener)
	return back, server
}

func (c *callback) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	select {
	case c.answers <- r.URL.Query():
	default: // the page was loaded again
	}
	var shown struct{ Ended, OK bool }
	select {
	case <-c.ended:
		shown.Ended, shown.OK = true, c.ok
	case <-time.After(pageWait):
	case <-r.Context().Done():
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	backPage.Execute(w, shown)
}

// end lets the page say whether the sign-in went through.
func (c *callback) end(ok bool) {
	c.ok = ok
	close(c.ended)
}

// stop closes server once its page has been sent, or after a few seconds.
func stop(server *http.Server) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	server.Shutdown(ctx)
}
