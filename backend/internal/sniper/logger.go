package sniper

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/Agonie0v0/oci-arm-sniper/backend/internal/config"
)

const (
	defaultRingCapacity = 500
	defaultMaxFileBytes = 10 * 1024 * 1024 // 10 MiB
	subscriberBufSize   = 64
)

// StreamEvent represents an event fanned out to SSE subscribers.
type StreamEvent struct {
	Type   string               `json:"type"` // "log" | "status"
	Log    *config.LogEntry     `json:"log,omitempty"`
	Status *config.SniperStatus `json:"status,omitempty"`
}

// LogHub maintains a thread-safe in-memory ring buffer of logs, an optional
// size-rotating log file, stdout mirroring, and non-blocking SSE fan-out.
type LogHub struct {
	mu sync.Mutex

	ring    []config.LogEntry
	ringCap int
	start   int
	count   int
	nextID  int64

	filePath     string
	maxFileBytes int64
	backupCount  int
	file         *os.File
	currentSize  int64

	stdout  io.Writer
	nowFunc func() time.Time

	subs   map[chan StreamEvent]struct{}
	closed bool
}

// NewLogHub creates a LogHub with ring buffer capacity, optional rotating log file,
// and SSE subscriber fan-out. If logFilePath is empty, file I/O is skipped.
func NewLogHub(logFilePath string, ringCapacity int, maxFileBytes int64, backupCount int) (*LogHub, error) {
	if ringCapacity <= 0 {
		ringCapacity = defaultRingCapacity
	}
	if maxFileBytes <= 0 {
		maxFileBytes = defaultMaxFileBytes
	}
	if backupCount < 0 {
		backupCount = 0
	}

	hub := &LogHub{
		ring:         make([]config.LogEntry, ringCapacity),
		ringCap:      ringCapacity,
		filePath:     logFilePath,
		maxFileBytes: maxFileBytes,
		backupCount:  backupCount,
		stdout:       os.Stdout,
		nowFunc:      time.Now,
		subs:         make(map[chan StreamEvent]struct{}),
	}

	if logFilePath != "" {
		if err := hub.openFileLocked(); err != nil {
			return nil, err
		}
	}

	return hub, nil
}

func (h *LogHub) openFileLocked() error {
	dir := filepath.Dir(h.filePath)
	if dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("create log dir: %w", err)
		}
	}
	f, err := os.OpenFile(h.filePath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return fmt.Errorf("open log file: %w", err)
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return fmt.Errorf("stat log file: %w", err)
	}
	h.file = f
	h.currentSize = info.Size()
	return nil
}

func (h *LogHub) rotateLocked() error {
	if h.file != nil {
		_ = h.file.Close()
		h.file = nil
	}

	if h.backupCount == 0 {
		// Truncate current file when no backups are retained.
		f, err := os.OpenFile(h.filePath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
		if err != nil {
			return fmt.Errorf("truncate log file: %w", err)
		}
		h.file = f
		h.currentSize = 0
		return nil
	}

	oldest := fmt.Sprintf("%s.%d", h.filePath, h.backupCount)
	_ = os.Remove(oldest)

	for i := h.backupCount - 1; i >= 1; i-- {
		src := fmt.Sprintf("%s.%d", h.filePath, i)
		dst := fmt.Sprintf("%s.%d", h.filePath, i+1)
		if _, err := os.Stat(src); err == nil {
			_ = os.Remove(dst)
			if err := os.Rename(src, dst); err != nil {
				return fmt.Errorf("rotate %s -> %s: %w", src, dst, err)
			}
		}
	}

	firstBackup := fmt.Sprintf("%s.1", h.filePath)
	if _, err := os.Stat(h.filePath); err == nil {
		_ = os.Remove(firstBackup)
		if err := os.Rename(h.filePath, firstBackup); err != nil {
			return fmt.Errorf("rotate %s -> %s: %w", h.filePath, firstBackup, err)
		}
	}

	return h.openFileLocked()
}

// Log records a formatted log entry into the ring buffer, stdout, optional rotating file,
// and fans it out non-blockingly to all active SSE subscribers.
func (h *LogHub) Log(level, format string, args ...any) {
	lvl := strings.ToUpper(strings.TrimSpace(level))
	if lvl == "" {
		lvl = "INFO"
	}

	msg := format
	if len(args) > 0 {
		msg = fmt.Sprintf(format, args...)
	}

	h.mu.Lock()
	defer h.mu.Unlock()

	now := h.nowFunc()
	h.nextID++
	entry := config.LogEntry{
		ID:        h.nextID,
		Timestamp: now,
		Level:     lvl,
		Message:   msg,
	}

	// Append to ring buffer.
	if h.count < h.ringCap {
		idx := (h.start + h.count) % h.ringCap
		h.ring[idx] = entry
		h.count++
	} else {
		h.ring[h.start] = entry
		h.start = (h.start + 1) % h.ringCap
	}

	line := fmt.Sprintf("[%s] [%s] %s\n", now.Format("2006-01-02 15:04:05"), lvl, msg)

	// Print to stdout.
	if h.stdout != nil {
		_, _ = io.WriteString(h.stdout, line)
	}

	// Write to rotating file if configured and hub is open.
	if !h.closed && h.filePath != "" {
		if h.file == nil {
			_ = h.openFileLocked()
		}
		if h.file != nil {
			lineLen := int64(len(line))
			if h.currentSize > 0 && (h.currentSize >= h.maxFileBytes || h.currentSize+lineLen > h.maxFileBytes) {
				_ = h.rotateLocked()
			}
			if h.file != nil {
				if n, err := h.file.WriteString(line); err == nil {
					h.currentSize += int64(n)
				}
			}
		}
	}

	// Fan out to SSE subscribers without blocking.
	if !h.closed {
		entryCopy := entry
		h.fanoutLocked(StreamEvent{
			Type: "log",
			Log:  &entryCopy,
		})
	}
}

// Info logs an INFO-level message.
func (h *LogHub) Info(format string, args ...any) {
	h.Log("INFO", format, args...)
}

// Warn logs a WARN-level message.
func (h *LogHub) Warn(format string, args ...any) {
	h.Log("WARN", format, args...)
}

// Error logs an ERROR-level message.
func (h *LogHub) Error(format string, args ...any) {
	h.Log("ERROR", format, args...)
}

// Success logs a SUCCESS-level message.
func (h *LogHub) Success(format string, args ...any) {
	h.Log("SUCCESS", format, args...)
}

// Recent returns up to limit most recent log entries in chronological order.
// If limit <= 0 or limit >= buffered count, all buffered entries are returned.
func (h *LogHub) Recent(limit int) []config.LogEntry {
	h.mu.Lock()
	defer h.mu.Unlock()

	if h.count == 0 {
		return []config.LogEntry{}
	}

	n := h.count
	if limit > 0 && limit < n {
		n = limit
	}

	offset := h.count - n
	out := make([]config.LogEntry, n)
	for i := 0; i < n; i++ {
		idx := (h.start + offset + i) % h.ringCap
		out[i] = h.ring[idx]
	}
	return out
}

// Clear empties the in-memory ring buffer.
func (h *LogHub) Clear() {
	h.mu.Lock()
	defer h.mu.Unlock()

	for i := range h.ring {
		h.ring[i] = config.LogEntry{}
	}
	h.start = 0
	h.count = 0
}

// FilePath returns the configured log file path (may be empty).
func (h *LogHub) FilePath() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.filePath
}

// Subscribe registers a new SSE subscriber channel and returns an unsubscribe cleanup function.
func (h *LogHub) Subscribe() (<-chan StreamEvent, func()) {
	ch := make(chan StreamEvent, subscriberBufSize)

	h.mu.Lock()
	if h.closed {
		close(ch)
		h.mu.Unlock()
		return ch, func() {}
	}
	h.subs[ch] = struct{}{}
	h.mu.Unlock()

	var once sync.Once
	unsub := func() {
		once.Do(func() {
			h.mu.Lock()
			if _, ok := h.subs[ch]; ok {
				delete(h.subs, ch)
				close(ch)
			}
			h.mu.Unlock()
		})
	}
	return ch, unsub
}

// BroadcastStatus pushes a deep-cloned SniperStatus snapshot to all SSE subscribers.
func (h *LogHub) BroadcastStatus(status config.SniperStatus) {
	h.mu.Lock()
	defer h.mu.Unlock()

	if h.closed {
		return
	}

	cloned := cloneStatus(status)
	h.fanoutLocked(StreamEvent{
		Type:   "status",
		Status: &cloned,
	})
}

func (h *LogHub) fanoutLocked(ev StreamEvent) {
	for ch := range h.subs {
		select {
		case ch <- ev:
		default:
			// Drop oldest buffered event to make room so slow subscribers never block.
			select {
			case <-ch:
			default:
			}
			select {
			case ch <- ev:
			default:
			}
		}
	}
}

// Close closes the underlying log file (if any) and all active subscriber channels.
func (h *LogHub) Close() error {
	h.mu.Lock()
	defer h.mu.Unlock()

	if h.closed {
		return nil
	}
	h.closed = true

	for ch := range h.subs {
		delete(h.subs, ch)
		close(ch)
	}

	if h.file != nil {
		err := h.file.Close()
		h.file = nil
		return err
	}
	return nil
}
