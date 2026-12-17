package desktop

import (
	"os/exec"
	"sync"
	"unicode/utf8"
)

// deviceVoice is the computer's own voice, which says the event "speak".
// There is one, as there is one app in the process.
var deviceVoice mouth

// mouth says the pieces of text queued for it one after the other, through
// the system's speech program (speak_windows.go, speak_other.go), and
// counts the characters said since the last hush.
type mouth struct {
	mu      sync.Mutex
	waiting []string
	saying  *exec.Cmd // the piece being said, or nil
	said    int64     // characters said since the last hush
	hushes  int       // a piece said before the last hush counts for nothing
	running bool      // run runs
}

// Speaks says why this computer can't speak in its own voice, or nil.
func (Host) Speaks() error {
	_, err := exec.LookPath(speechProgram)
	return err
}

// say queues text to be said.
func (m *mouth) say(text string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.waiting = append(m.waiting, text)
	if !m.running {
		m.running = true
		go m.run()
	}
}

// hush stops what is said and drops what waits, at once.
func (m *mouth) hush() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.hushes++
	m.waiting, m.said = nil, 0
	if m.saying != nil {
		_ = m.saying.Process.Kill()
		stopSaying() // before the next piece starts
	}
}

// heard is how many characters were said since the last hush.
func (m *mouth) heard() int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.said
}

// run says the waiting pieces in turn. One the computer can't say counts
// as said, so talk doesn't wait for it.
func (m *mouth) run() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for len(m.waiting) > 0 {
		text, hushes := m.waiting[0], m.hushes
		m.waiting = m.waiting[1:]
		if cmd := sayCommand(text); cmd.Start() == nil {
			m.saying = cmd
			m.mu.Unlock()
			_ = cmd.Wait()
			m.mu.Lock()
			m.saying = nil
		}
		if hushes == m.hushes {
			m.said += int64(utf8.RuneCountInString(text))
		}
	}
	m.running = false
}
