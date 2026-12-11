package httpapi

import (
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/zm/ewelink-lan-ctl/internal/store"
)

const (
	requestLogsPath = "/api/v1/request-logs"
	requestLogLimit = 200
)

type chargingLogInput struct {
	BatteryLevel  int `json:"battery_level"`
	LowThreshold  int `json:"low_threshold"`
	HighThreshold int `json:"high_threshold"`
}

type requestLog struct {
	Timestamp  time.Time         `json:"timestamp"`
	ClientIP   string            `json:"client_ip,omitempty"`
	Method     string            `json:"method"`
	Route      string            `json:"route"`
	DeviceID   string            `json:"device_id,omitempty"`
	Status     int               `json:"status"`
	DurationMS int64             `json:"duration_ms"`
	ErrorCode  string            `json:"error_code,omitempty"`
	Charging   *chargingLogInput `json:"charging,omitempty"`
	Action     string            `json:"action,omitempty"`
}

type requestLogBuffer struct {
	path    string
	mu      sync.Mutex
	entries [requestLogLimit]requestLog
	next    int
	size    int
}

// load restores the newest records before serving requests. A read error leaves the original file intact.
func (b *requestLogBuffer) load(path string) error {
	if path == "" {
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err == nil {
		var entries []requestLog
		if err := json.Unmarshal(data, &entries); err != nil {
			return err
		}
		for i := min(len(entries), len(b.entries)) - 1; i >= 0; i-- {
			b.push(entries[i])
		}
	}
	b.path = path
	return nil
}

func (b *requestLogBuffer) add(entry requestLog) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.push(entry)
	if b.path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(b.path), 0o700); err != nil {
		return err
	}
	return store.ReplaceJSONFile(b.path, b.snapshotLocked())
}

func (b *requestLogBuffer) push(entry requestLog) {
	b.entries[b.next] = entry
	b.next = (b.next + 1) % len(b.entries)
	b.size = min(b.size+1, len(b.entries))
}

func (b *requestLogBuffer) snapshot() []requestLog {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.snapshotLocked()
}

func (b *requestLogBuffer) snapshotLocked() []requestLog {
	entries := make([]requestLog, b.size)
	for i := range entries {
		entries[i] = b.entries[(b.next+len(b.entries)-1-i)%len(b.entries)]
	}
	return entries
}

type requestLogResponse struct {
	http.ResponseWriter
	entry requestLog
}

func (w *requestLogResponse) WriteHeader(status int) {
	if w.entry.Status == 0 && status >= 200 {
		w.entry.Status = status
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *requestLogResponse) Write(data []byte) (int, error) {
	if w.entry.Status == 0 {
		w.entry.Status = http.StatusOK
	}
	return w.ResponseWriter.Write(data)
}

func (w *requestLogResponse) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (a *api) logSwitchRequest(route string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		logged := &requestLogResponse{ResponseWriter: w}
		next(logged, r)
		entry := logged.entry
		if entry.Action != "on" && entry.Action != "off" {
			return
		}
		entry.Timestamp = start.UTC()
		entry.ClientIP = requestClientIP(r.RemoteAddr)
		entry.Method = http.MethodPut
		entry.Route = route
		entry.DeviceID = strings.Clone(r.PathValue("device_id"))
		entry.DurationMS = time.Since(start).Milliseconds()
		if err := a.requestLogs.add(entry); err != nil {
			a.logger.Warn("request log could not be saved", "category", "request_log_write")
		}
	}
}

func requestClientIP(remoteAddr string) string {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		return ""
	}
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return ""
	}
	return addr.WithZone("").Unmap().String()
}

func (a *api) listRequestLogs(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, struct {
		Limit int          `json:"limit"`
		Logs  []requestLog `json:"logs"`
	}{Limit: requestLogLimit, Logs: a.requestLogs.snapshot()})
}
