package bind

import (
	"context"
	"time"

	"github.com/heyxenon/xenon-core/libxenon/internal/words"
	"github.com/heyxenon/xenon-core/libxenon/network"
)

// codeRetry is how soon a device asks again when the join service gave it
// no code.
const codeRetry = 5 * time.Second

// signIn joins the way the device can sign in: one with a browser shows the
// sign-in link, and one without shows a code to type on a device already in
// the network.
func (x *Xenon) signIn(c network.Config) (*network.Node, error) {
	if !x.joinWithCode {
		return network.Ask(x.ctx, c, func(link string) { x.send("link", map[string]string{"link": link}) })
	}
	device, err := network.DeviceID(c.Secrets)
	if err != nil {
		return nil, err
	}
	stop := func() {}
	defer func() { stop() }()
	return network.Ask(x.ctx, c, func(link string) {
		// A new sign-in link replaces the last one's codes.
		stop()
		var ctx context.Context
		ctx, stop = context.WithCancel(x.ctx)
		go x.showCodes(ctx, c.JoinURL, link, device)
	})
}

// showCodes shows a code for link, and a new one each time the last runs
// out, until ctx ends; device is this device's DeviceID.
func (x *Xenon) showCodes(ctx context.Context, url, link, device string) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(x.showCode(ctx, url, link, device)):
		}
	}
}

// showCode shows a new code for link and says when to ask for the next one.
func (x *Xenon) showCode(ctx context.Context, url, link, device string) time.Duration {
	code, err := network.AskCode(ctx, url, link, device)
	if err != nil {
		return codeRetry
	}
	x.send("code", code)
	return time.Duration(code.Minutes) * time.Minute
}

// deleteNetwork deletes node's network and the person's account once they
// say yes here, whatever the app asked before, as it can't be undone.
func (x *Xenon) deleteNetwork(node *network.Node) error {
	yes, err := x.ask(x.ctx, &words.Word{Key: "leave.delete_sure"}, &words.Word{Key: "leave.delete_yes"})
	if err != nil {
		return err
	}
	if !yes {
		return &words.Word{Key: "leave.delete_kept"}
	}
	return node.DeleteNetwork(x.ctx, x.config.MemberURL)
}
