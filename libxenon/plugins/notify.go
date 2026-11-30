package plugins

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
)

const mostButtons = 3

// Notice is what the tool notify posts on this device. The app shows it and
// tells the person's answer back as an Answer.
type Notice struct {
	ID      string   `json:"id"`
	Plugin  string   `json:"plugin,omitempty"` // the plugin that posted it, whose reply trigger hears the answer
	Title   string   `json:"title"`
	Text    string   `json:"text"`
	Buttons []string `json:"buttons,omitempty"` // up to 3
	Reply   string   `json:"reply,omitempty"`   // the hint in its reply box; no box without one
}

// Answer is how the person answered a Notice: the button they pressed, or
// the text they typed.
type Answer struct {
	Plugin string `json:"plugin"`
	Notice string `json:"notice,omitempty"` // its ID, which a drafted reply's Send needs
	Button string `json:"button,omitempty"`
	Text   string `json:"text,omitempty"`
}

// Notify posts n for plugin, or for nobody when plugin is "", and answers
// {"notice": its ID}.
func (p *Plugins) Notify(plugin string, n Notice) (map[string]any, error) {
	if err := checkNotice(n); err != nil {
		return nil, err
	}
	n.ID, n.Plugin = rand.Text(), plugin
	p.Tell("notify", n)
	return map[string]any{"notice": n.ID}, nil
}

// notifyFor posts the notice a plugin's call to notify describes.
func (p *Plugins) notifyFor(plugin string, args map[string]any) (map[string]any, error) {
	var n Notice
	data, err := json.Marshal(args)
	if err == nil {
		err = json.Unmarshal(data, &n)
	}
	if err != nil {
		return nil, errors.New(`notify takes {title, text, buttons?: up to 3 labels, reply?: the reply box's hint}.`)
	}
	return p.Notify(plugin, n)
}

func checkNotice(n Notice) error {
	switch {
	case strings.TrimSpace(n.Title) == "" && strings.TrimSpace(n.Text) == "":
		return errors.New("A notice needs a title or text.")
	case len(n.Buttons) > mostButtons:
		return fmt.Errorf("A notice has %d buttons at most.", mostButtons)
	case slices.ContainsFunc(n.Buttons, func(b string) bool { return strings.TrimSpace(b) == "" }):
		return errors.New("Each button needs a label, such as Done.")
	}
	return nil
}
