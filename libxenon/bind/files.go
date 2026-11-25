package bind

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/heyxenon/xenon/libxenon/tools"
)

// largestFile is the biggest file this device takes from another.
const largestFile = 512 << 20

// allowWait is how long the app's gate gets to answer, so an app that never
// answers fails the tool in seconds, not at the end of the turn.
const allowWait = 10 * time.Second

// sendFile puts a file in a device's xenon folder and returns the name it
// was kept under there. Another device takes it through its
// PUT /files/{name}; this device keeps a copy itself.
func (x *Xenon) sendFile(ctx context.Context, device, name string, file io.Reader) (string, error) {
	node, err := x.node()
	if err != nil {
		return "", err
	}
	if device == node.Name {
		return tools.Receive(x.files, name, file)
	}
	address := fmt.Sprintf("http://%s:%d/files/%s", device, x.config.PeerPort, url.PathEscape(name))
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, address, file)
	if err != nil {
		return "", err
	}
	res, err := node.HTTPClient().Do(req)
	// A device with nothing listening refuses the connection. tsnet names
	// that step "connect"; the system's dialer names it "dial".
	var op *net.OpError
	if errors.As(err, &op) && (op.Op == "connect" || op.Op == "dial") {
		return "", fmt.Errorf("%s can't take files; xenon may not be running there.", device)
	}
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	answer, err := io.ReadAll(res.Body)
	if err != nil {
		return "", err
	}
	if res.StatusCode != http.StatusOK {
		return "", fmt.Errorf("%s did not take %s: %s", device, name, strings.TrimSpace(string(answer)))
	}
	return string(answer), nil
}

// receive keeps a file another device sent in the xenon folder, and answers
// with the name it was kept under.
func (x *Xenon) receive(w http.ResponseWriter, r *http.Request) {
	name, err := tools.Receive(x.files, r.PathValue("name"), http.MaxBytesReader(w, r.Body, largestFile))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	fmt.Fprint(w, name)
}

// allow asks the app's gate for an access, e.g. "files". It goes to the app
// as the tool "allow", which answers with an error until the person allows it.
func (x *Xenon) allow(ctx context.Context, access string) error {
	ctx, cancel := context.WithTimeout(ctx, allowWait)
	defer cancel()
	_, err := x.runOnApp(ctx, "allow", map[string]any{"access": access})
	return err
}
