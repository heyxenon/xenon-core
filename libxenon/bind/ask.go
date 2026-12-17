package bind

import (
	"context"
	"errors"

	"github.com/heyxenon/xenon-core/libxenon/internal/words"
	"github.com/heyxenon/xenon-core/libxenon/permissions"
)

// ask asks the person question in the app, which yes answers, as the call
// "ask" {"question","yes"}, answered {"yes":true} or {"yes":false}.
func (x *Xenon) ask(ctx context.Context, question, yes *words.Word) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, permissions.AskWait)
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
