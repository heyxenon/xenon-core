package permissions

import "fmt"

// What the model reads when it can't go on; %s is the access, e.g. "your calendar".
const (
	saidNotNow     = "The person chose Not now when xenon asked for %s. Do not ask for it again in this task. Do the task another way if you can. If you can't, tell the person in one sentence what you couldn't do."
	keptOff        = "The person chose Not now for %s a short time ago, so xenon didn't ask again. Do the task another way if you can. If you can't, tell the person in one sentence what you couldn't do."
	nobodyAnswered = "Nobody answered when xenon asked for %s on this device. Tell the person in one sentence that the task needs it. This is not a refusal."
)

func refusal(words, access string) error {
	return fmt.Errorf(words, access)
}
