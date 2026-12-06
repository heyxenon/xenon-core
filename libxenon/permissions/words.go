package permissions

import (
	"errors"
	"fmt"
)

// What the model reads when it can't go on; %s is the access, e.g. "your calendar".
const (
	saidNotNow     = "The person chose Not now when xenon asked for %s. Do not ask for it again in this task. Do the task another way if you can. If you can't, tell the person in one sentence what you couldn't do."
	keptOff        = "The person chose Not now for %s a short time ago, so xenon didn't ask again. Do the task another way if you can. If you can't, tell the person in one sentence what you couldn't do."
	stillLacking   = "xenon still lacks %s on this device, though the person allowed it. Tell the person in one sentence what you couldn't do."
	nobodyAnswered = "Nobody answered when xenon asked for %s on this device. Tell the person in one sentence that the task needs it. This is not a refusal."
)

// hints tell the model more about an access the person may find hard to allow.
var hints = map[string]string{
	// Android's accessibility service, which Android blocks on a sideloaded build.
	"screen control": "To allow it, the person turns on xenon in the phone's Accessibility settings. On a sideloaded build, Settings can block this. Then the person opens xenon's App info, taps the menu, and taps Allow restricted settings.",
}

func refusal(words, access string) error {
	said := fmt.Sprintf(words, access)
	if hint := hints[access]; hint != "" {
		said += " " + hint
	}
	return errors.New(said)
}
