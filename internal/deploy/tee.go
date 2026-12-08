package deploy

import (
	"io"
	"sync"
	"time"
)

// logTimestampFormat prefixes every stored deployment-log line. The live
// stream stays clean (events carry their own `at`), and the logs endpoint
// strips the prefix unless timestamps are requested, so old consumers see
// byte-identical output.
const logTimestampFormat = "2006-01-02T15:04:05.000Z"

func logTimestampPrefix() string {
	return time.Now().UTC().Format(logTimestampFormat) + " "
}

// maxDeploymentLogBytes caps one durable build log. A runaway install/build can
// otherwise fill the data volume with output that nobody will read.
const maxDeploymentLogBytes = 50 << 20

// teeWriter mirrors deployment output to the durable log file and to connected
// browsers. Doing both through a single io.Writer keeps the pipeline free of
// any transport concern.
type teeWriter struct {
	file        io.Writer
	hub         Emitter
	id          string
	limit       int64
	written     int64
	truncated   bool
	mu          sync.Mutex
	buffer      []byte
	atLineStart bool
}

func newTeeWriter(file io.Writer, hub Emitter, deploymentID string) *teeWriter {
	return &teeWriter{file: file, hub: hub, id: deploymentID, limit: maxDeploymentLogBytes, atLineStart: true}
}

// prefixLines returns p with a timestamp inserted at the start of every
// line (continuation chunks of a long line are not re-prefixed). Only the
// durable file stream is prefixed; the live hub stream stays clean.
func (w *teeWriter) prefixLines(p []byte) []byte {
	if len(p) == 0 {
		return p
	}
	out := make([]byte, 0, len(p)+32)
	for _, b := range p {
		if w.atLineStart && b != '\n' {
			out = append(out, logTimestampPrefix()...)
			w.atLineStart = false
		}
		out = append(out, b)
		if b == '\n' {
			w.atLineStart = true
		}
	}
	return out
}

// Write appends a chunk to the log file and flushes complete lines to browsers.
// The file is capped; live output keeps flowing to the UI.
func (w *teeWriter) Write(p []byte) (int, error) {
	written := len(p)
	w.mu.Lock()
	fileBytes := w.prefixLines(p)
	if !w.truncated {
		remaining := w.limit - w.written
		keep := int64(len(fileBytes))
		if keep > remaining {
			keep = remaining
		}
		if keep > 0 {
			if _, err := w.file.Write(fileBytes[:keep]); err != nil {
				w.mu.Unlock()
				return 0, err
			}
			w.written += keep
		}
		if keep < int64(len(fileBytes)) {
			w.truncated = true
			notice := "[!] log file truncated at 50 MiB; later output is only streamed live\n"
			if _, err := w.file.Write([]byte(logTimestampPrefix() + notice)); err != nil {
				w.mu.Unlock()
				return 0, err
			}
			// Copy before appending: p belongs to the caller and may have
			// spare capacity that a later write reuses.
			live := append([]byte(nil), p...)
			p = append(live, []byte("\n"+notice)...)
		}
	}

	w.buffer = append(w.buffer, p...)
	for {
		idx := indexByte(w.buffer, '\n')
		if idx < 0 {
			break
		}
		line := string(w.buffer[:idx])
		w.buffer = w.buffer[idx+1:]
		if w.hub != nil {
			w.hub.BroadcastDeployment(w.id, map[string]any{
				"deploymentId": w.id,
				"event":        "log",
				"line":         line,
				"at":           time.Now().UTC(),
			})
		}
	}
	// A process can emit megabytes without a newline (progress bars, binary
	// dumps). Bound the partial-line buffer as well as the log file.
	if len(w.buffer) > 64*1024 {
		if w.hub != nil {
			w.hub.BroadcastDeployment(w.id, map[string]any{
				"deploymentId": w.id,
				"event":        "log",
				"line":         string(w.buffer),
				"at":           time.Now().UTC(),
			})
		}
		w.buffer = nil
	}
	w.mu.Unlock()
	return written, nil
}

// Flush pushes any unterminated trailing line.
func (w *teeWriter) Flush() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.buffer) == 0 || w.hub == nil {
		w.buffer = nil
		return
	}
	w.hub.BroadcastDeployment(w.id, map[string]any{
		"deploymentId": w.id,
		"event":        "log",
		"line":         string(w.buffer),
		"at":           time.Now().UTC(),
	})
	w.buffer = nil
}

func indexByte(b []byte, c byte) int {
	for i, v := range b {
		if v == c {
			return i
		}
	}
	return -1
}
