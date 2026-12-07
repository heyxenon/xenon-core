package voice

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
)

// SpeechRate is the natural voice's samples a second.
const SpeechRate = 24000

// Say has the natural voice's llama-server say text, handing got its sound
// as it is made: 24 kHz mono float32 little-endian, in pieces of whole
// samples. Cancelling ctx stops it, as a hush does.
func Say(ctx context.Context, voice *http.Client, text string, got func(pcm []byte)) error {
	body, _ := json.Marshal(map[string]any{"input": text, "stream": true, "response_format": "pcm"})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://llama/tts", bytes.NewReader(body))
	if err != nil {
		return err
	}
	resp, err := voice.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		said, _ := io.ReadAll(resp.Body)
		return errors.New(resp.Status + ": " + strings.TrimSpace(string(said)))
	}
	buf := make([]byte, 16<<10)
	held := 0 // bytes of a sample cut off at the end of the last read
	for {
		n, err := resp.Body.Read(buf[held:])
		if whole := (held + n) / 4 * 4; whole > 0 {
			got(append([]byte(nil), buf[:whole]...))
			held = copy(buf, buf[whole:held+n])
		} else {
			held += n
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}
