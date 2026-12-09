package httpapi

import (
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"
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
	mu      sync.Mutex
	entries [requestLogLimit]requestLog
	next    int
	size    int
}

func (b *requestLogBuffer) add(entry requestLog) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.entries[b.next] = entry
	b.next = (b.next + 1) % len(b.entries)
	b.size = min(b.size+1, len(b.entries))
}

func (b *requestLogBuffer) snapshot() []requestLog {
	b.mu.Lock()
	defer b.mu.Unlock()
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

func identifyRequestRoute(route string, handler http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if logged, ok := w.(*requestLogResponse); ok {
			logged.entry.Route = route
			if id := r.PathValue("device_id"); validDeviceID(id) {
				logged.entry.DeviceID = strings.Clone(id)
			}
		}
		handler(w, r)
	}
}

func (a *api) logClientRequests(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		if path == requestLogsPath || (path != "/api/v1" && !strings.HasPrefix(path, "/api/v1/")) {
			next(w, r)
			return
		}
		start := time.Now()
		logged := &requestLogResponse{ResponseWriter: w, entry: requestLog{
			Timestamp: start.UTC(),
			ClientIP:  requestClientIP(r.RemoteAddr),
			Method:    strings.Clone(r.Method[:min(len(r.Method), 32)]),
			Route:     "/api/v1/*",
		}}
		next(logged, r)
		if logged.entry.Status == 0 {
			logged.entry.Status = http.StatusOK
		}
		logged.entry.DurationMS = time.Since(start).Milliseconds()
		a.requestLogs.add(logged.entry)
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
