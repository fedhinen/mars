package awscli

import (
	"strings"
	"sync"
)

const tailBufferLimit = 4 << 10

// tailBuffer is a concurrency-safe io.Writer that keeps only the most recent
// output of a background process, so failures can be explained without
// retaining unbounded logs for long-lived tunnels.
type tailBuffer struct {
	mu   sync.Mutex
	data []byte
}

func (b *tailBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.data = append(b.data, p...)
	if overflow := len(b.data) - tailBufferLimit; overflow > 0 {
		b.data = append(b.data[:0], b.data[overflow:]...)
	}
	return len(p), nil
}

// lastLines returns up to n trailing non-empty lines joined by " | ".
func (b *tailBuffer) lastLines(n int) string {
	b.mu.Lock()
	text := string(b.data)
	b.mu.Unlock()
	lines := []string{}
	for _, line := range strings.Split(text, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			lines = append(lines, line)
		}
	}
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, " | ")
}
