package bind

import (
	"context"
	"errors"
	"time"

	"github.com/heyxenon/xenon/libxenon/internal/words"
)

// allowWait is how long the app's gate gets to answer, so an app that never
// answers fails the tool in seconds, not at the end of the turn.
const allowWait = 10 * time.Second

// allow asks the app's gate for an access, e.g. "files". It goes to the app
// as the tool "allow", which answers with an error until the person allows it.
func (x *Xenon) allow(ctx context.Context, access string) error {
	ctx, cancel := context.WithTimeout(ctx, allowWait)
	defer cancel()
	_, err := x.runOnApp(ctx, "allow", map[string]any{"access": access})
	return err
}

// askWait is how long the person gets to answer a question.
const askWait = 2 * time.Minute

// ask asks the person question in the app, which yes answers, as the call
// "ask" {"question","yes"}, answered {"yes":true} or {"yes":false}.
func (x *Xenon) ask(ctx context.Context, question, yes *words.Word) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, askWait)
	defer cancel()
	answer, err := x.runOnApp(ctx, "ask", map[string]any{"question": question, "yes": yes})
	if errors.Is(err, context.DeadlineExceeded) {
		return false, errors.New("The person didn't answer.")
	}
	if err != nil {
		return false, err
	}
	said, _ := answer["yes"].(bool)
	return said, nil
}
