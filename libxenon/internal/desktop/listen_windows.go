package desktop

import "github.com/heyxenon/xenon-core/libxenon/internal/echomic"

// listenEchoFree hears through Windows' echo cancelling, which takes out all
// the speaker plays: the natural voice and the device voice alike.
func listenEchoFree(hear func(pcm []byte)) (stop func(), err error) {
	return echomic.Open(hear)
}
