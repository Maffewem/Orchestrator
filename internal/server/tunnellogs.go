package server

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Tunnel logs: Cloudflare can stream a tunnel's request-level log (the same feed as
// `cloudflared tail` and the dashboard's "Live logs" tab). The server asks the Cloudflare API for a
// short-lived management token, opens one websocket to Cloudflare's management endpoint per device
// while somebody is watching, and keeps the newest entries in memory only. The browser long-polls
// this buffer; neither Cloudflare token ever reaches it.

const (
	cfMgmtDefault   = "https://management.argotunnel.com"
	tunnelLogCap    = 2000             // entries kept per device
	tunnelLogIdle   = 45 * time.Second // the stream stops when no browser has asked for this long
	tunnelLogWait   = 15 * time.Second // longest a poll waits for news
	tunnelLogRetry  = 10 * time.Second // minimum gap before a failed stream is retried by a new poll
	tunnelLogMaxRaw = 16 << 10         // largest single log entry kept
)

type tunnelLogEntry struct {
	Seq     int64           `json:"seq"`
	Time    string          `json:"time"`
	Level   string          `json:"level"`
	Host    string          `json:"host,omitempty"`
	Event   string          `json:"event"`
	Message string          `json:"message"`
	Raw     json.RawMessage `json:"raw"`
}

type tunnelLogSession struct {
	mu      sync.Mutex
	entries []tunnelLogEntry
	seq     int64
	status  string // connecting | streaming | error
	err     string
	hint    string // "token" when the failure is about the Cloudflare token or permission
	polled  time.Time
	failed  time.Time
	running bool
	wake    chan struct{}
}

type tunnelLogHub struct {
	mu sync.Mutex
	m  map[string]*tunnelLogSession
}

func (h *tunnelLogHub) get(id string) *tunnelLogSession {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.m == nil {
		h.m = map[string]*tunnelLogSession{}
	}
	ss := h.m[id]
	if ss == nil {
		ss = &tunnelLogSession{wake: make(chan struct{}), status: "connecting"}
		h.m[id] = ss
	}
	return ss
}

func (ss *tunnelLogSession) notify() {
	close(ss.wake)
	ss.wake = make(chan struct{})
}

func (ss *tunnelLogSession) add(e tunnelLogEntry) {
	ss.mu.Lock()
	defer ss.mu.Unlock()
	ss.seq++
	e.Seq = ss.seq
	ss.entries = append(ss.entries, e)
	if len(ss.entries) > tunnelLogCap {
		ss.entries = append([]tunnelLogEntry(nil), ss.entries[len(ss.entries)-tunnelLogCap:]...)
	}
	ss.notify()
}

func (ss *tunnelLogSession) setStatus(st, msg, hint string) {
	ss.mu.Lock()
	ss.status, ss.err, ss.hint = st, msg, hint
	if st == "error" {
		ss.failed = time.Now()
		ss.running = false
	}
	ss.notify()
	ss.mu.Unlock()
}

// parseTunnelLogs turns one websocket message from Cloudflare into entries. Messages look like
// {"type":"logs","logs":[{"time":..,"level":..,"event":..,"message":..,"fields":{..}}]}.
func parseTunnelLogs(msg []byte) []tunnelLogEntry {
	var m struct {
		Type string            `json:"type"`
		Logs []json.RawMessage `json:"logs"`
	}
	if json.Unmarshal(msg, &m) != nil || m.Type != "logs" {
		return nil
	}
	var out []tunnelLogEntry
	for _, raw := range m.Logs {
		if len(raw) > tunnelLogMaxRaw {
			continue
		}
		var l struct {
			Time    string         `json:"time"`
			Level   string         `json:"level"`
			Event   string         `json:"event"`
			Message string         `json:"message"`
			Host    string         `json:"hostName"`
			Fields  map[string]any `json:"fields"`
		}
		if json.Unmarshal(raw, &l) != nil {
			continue
		}
		host := l.Host
		if host == "" {
			for _, k := range []string{"hostName", "hostname", "connIndex"} {
				if v, ok := l.Fields[k].(string); ok {
					host = v
					break
				}
			}
		}
		out = append(out, tunnelLogEntry{Time: l.Time, Level: strings.ToLower(l.Level), Host: host, Event: strings.ToLower(l.Event), Message: l.Message, Raw: raw})
	}
	return out
}

// ---- minimal websocket client (RFC 6455), enough for one JSON-over-text stream ----

type wsConn struct {
	rw io.ReadWriteCloser
	br *bufio.Reader
	mu sync.Mutex
}

func wsDial(ctx context.Context, rawURL string) (*wsConn, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, err
	}
	// The HTTP transport speaks http(s); the Upgrade header makes it a websocket.
	u.Scheme = map[string]string{"wss": "https", "ws": "http"}[u.Scheme]
	key := make([]byte, 16)
	rand.Read(key)
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Upgrade", "websocket")
	req.Header.Set("Sec-WebSocket-Version", "13")
	req.Header.Set("Sec-WebSocket-Key", base64.StdEncoding.EncodeToString(key))
	// HTTP/1.1 only (an upgrade can't ride HTTP/2); the default transport keeps proxy support.
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.TLSNextProto = map[string]func(string, *tls.Conn) http.RoundTripper{}
	tr.ForceAttemptHTTP2 = false
	resp, err := tr.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusSwitchingProtocols {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		resp.Body.Close()
		return nil, &wsStatusError{Status: resp.StatusCode, Body: strings.TrimSpace(string(b))}
	}
	rw, ok := resp.Body.(io.ReadWriteCloser)
	if !ok {
		resp.Body.Close()
		return nil, errors.New("websocket upgrade not supported by the HTTP client")
	}
	return &wsConn{rw: rw, br: bufio.NewReader(rw)}, nil
}

type wsStatusError struct {
	Status int
	Body   string
}

func (e *wsStatusError) Error() string {
	return fmt.Sprintf("Cloudflare refused the log stream (HTTP %d)%s", e.Status, map[bool]string{true: ": " + e.Body, false: ""}[e.Body != ""])
}

func (c *wsConn) writeFrame(op byte, payload []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	hdr := []byte{0x80 | op}
	switch n := len(payload); {
	case n < 126:
		hdr = append(hdr, 0x80|byte(n))
	case n < 1<<16:
		hdr = append(hdr, 0x80|126, byte(n>>8), byte(n))
	default:
		hdr = append(hdr, 0x80|127)
		hdr = binary.BigEndian.AppendUint64(hdr, uint64(n))
	}
	mask := make([]byte, 4)
	rand.Read(mask)
	hdr = append(hdr, mask...)
	masked := make([]byte, len(payload))
	for i, b := range payload {
		masked[i] = b ^ mask[i%4]
	}
	_, err := c.rw.Write(append(hdr, masked...))
	return err
}

// readMessage returns the next text message, answering pings and failing on close.
func (c *wsConn) readMessage() ([]byte, error) {
	var msg []byte
	for {
		h := make([]byte, 2)
		if _, err := io.ReadFull(c.br, h); err != nil {
			return nil, err
		}
		fin, op, n := h[0]&0x80 != 0, h[0]&0x0f, int64(h[1]&0x7f)
		switch n {
		case 126:
			b := make([]byte, 2)
			if _, err := io.ReadFull(c.br, b); err != nil {
				return nil, err
			}
			n = int64(binary.BigEndian.Uint16(b))
		case 127:
			b := make([]byte, 8)
			if _, err := io.ReadFull(c.br, b); err != nil {
				return nil, err
			}
			n = int64(binary.BigEndian.Uint64(b))
		}
		if n < 0 || n > 8<<20 {
			return nil, errors.New("websocket frame too large")
		}
		var mask []byte
		if h[1]&0x80 != 0 {
			mask = make([]byte, 4)
			if _, err := io.ReadFull(c.br, mask); err != nil {
				return nil, err
			}
		}
		p := make([]byte, n)
		if _, err := io.ReadFull(c.br, p); err != nil {
			return nil, err
		}
		for i := range p {
			if mask != nil {
				p[i] ^= mask[i%4]
			}
		}
		switch op {
		case 0x8:
			return nil, io.EOF
		case 0x9:
			c.writeFrame(0xA, p)
		case 0xA:
		case 0x0, 0x1, 0x2:
			msg = append(msg, p...)
			if fin {
				return msg, nil
			}
		}
	}
}

// ---- stream lifecycle ----

func (s *Server) cfMgmtBase() string {
	if s.cfMgmtURL != "" {
		return s.cfMgmtURL
	}
	return cfMgmtDefault
}

// runTunnelLogs keeps one stream open for a device until nobody has polled for a while.
func (s *Server) runTunnelLogs(deviceID string, ss *tunnelLogSession) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	for {
		ss.mu.Lock()
		idle := time.Since(ss.polled) > tunnelLogIdle
		if idle {
			ss.running = false
			ss.status = "connecting"
		}
		ss.mu.Unlock()
		if idle {
			return
		}
		err := s.streamTunnelLogsOnce(ctx, deviceID, ss)
		if err != nil {
			hint := ""
			var se *wsStatusError
			var ce *cfError
			if (errors.As(err, &se) && (se.Status == 401 || se.Status == 403)) || (errors.As(err, &ce) && (ce.Status == 401 || ce.Status == 403)) {
				hint = "token"
			}
			ss.setStatus("error", err.Error(), hint)
			return
		}
		// Clean end (Cloudflare holds a session open for one hour): reconnect.
		ss.setStatus("connecting", "", "")
	}
}

func (s *Server) streamTunnelLogsOnce(ctx context.Context, deviceID string, ss *tunnelLogSession) error {
	cfg, ok := s.tunnelConfig(ctx, deviceID)
	if !ok {
		return errors.New("this device has no Cloudflare Tunnel")
	}
	tt, err := parseTunnelToken(cfg.Token)
	if err != nil {
		return err
	}
	cf := s.cloudflareToken(ctx)
	if cf == "" {
		return errors.New("connect Cloudflare in Settings first; the API token (Account > Cloudflare Tunnel > Edit) is what opens the log stream")
	}
	var mgmt string
	path := "/accounts/" + tt.Account + "/cfd_tunnel/" + tt.Tunnel + "/management"
	if err := s.cfCall(ctx, cf, http.MethodPost, path, map[string]any{"resources": []string{"logs"}}, &mgmt); err != nil {
		return fmt.Errorf("couldn't get a log-stream token from Cloudflare (the API token needs Account > Cloudflare Tunnel > Edit): %s", strings.TrimPrefix(err.Error(), "cloudflare: "))
	}
	base := strings.Replace(strings.Replace(s.cfMgmtBase(), "https://", "wss://", 1), "http://", "ws://", 1)
	conn, err := wsDial(ctx, base+"/logs?access_token="+url.QueryEscape(mgmt))
	if err != nil {
		return err
	}
	defer conn.rw.Close()
	start, _ := json.Marshal(map[string]any{"type": "start_streaming", "filters": map[string]any{"level": "debug", "sampling": 1.0}})
	if err := conn.writeFrame(0x1, start); err != nil {
		return err
	}
	ss.setStatus("streaming", "", "")
	// Close the connection when nobody is watching any more so the read below unblocks.
	done := make(chan struct{})
	defer close(done)
	go func() {
		t := time.NewTicker(5 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-done:
				return
			case <-t.C:
				ss.mu.Lock()
				idle := time.Since(ss.polled) > tunnelLogIdle
				ss.mu.Unlock()
				if idle {
					conn.rw.Close()
					return
				}
			}
		}
	}()
	for {
		msg, err := conn.readMessage()
		if err != nil {
			ss.mu.Lock()
			idle := time.Since(ss.polled) > tunnelLogIdle
			ss.mu.Unlock()
			if idle || errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
		for _, e := range parseTunnelLogs(msg) {
			ss.add(e)
		}
	}
}

// handleTunnelLogs long-polls the buffered entries. Query: after (last seq seen), level (minimum),
// event, host (substring), limit.
func (s *Server) handleTunnelLogs(w http.ResponseWriter, r *http.Request) {
	d, ok := s.lookupDevice(w, r)
	if !ok {
		return
	}
	if _, ok := s.tunnelConfig(r.Context(), d.ID); !ok {
		writeError(w, http.StatusConflict, "this device has no Cloudflare Tunnel")
		return
	}
	q := r.URL.Query()
	after, _ := strconv.ParseInt(q.Get("after"), 10, 64)
	limit, _ := strconv.Atoi(q.Get("limit"))
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	minLevel := tunnelLevelRank[strings.ToLower(q.Get("level"))]
	event, host := strings.ToLower(q.Get("event")), strings.ToLower(q.Get("host"))

	ss := s.tunnelLogs.get(d.ID)
	ss.mu.Lock()
	ss.polled = time.Now()
	if !ss.running && (ss.status != "error" || time.Since(ss.failed) > tunnelLogRetry) {
		ss.running, ss.status, ss.err, ss.hint = true, "connecting", "", ""
		go s.runTunnelLogs(d.ID, ss)
	}
	ss.mu.Unlock()

	deadline := time.NewTimer(tunnelLogWait)
	defer deadline.Stop()
	for {
		ss.mu.Lock()
		var out []tunnelLogEntry
		for _, e := range ss.entries {
			if e.Seq <= after || tunnelLevelRank[e.Level] < minLevel || (event != "" && e.Event != event) || (host != "" && !strings.Contains(strings.ToLower(e.Host), host)) {
				continue
			}
			out = append(out, e)
		}
		if len(out) > limit {
			out = out[len(out)-limit:]
		}
		next, status, errMsg, hint, wake := ss.seq, ss.status, ss.err, ss.hint, ss.wake
		ss.mu.Unlock()
		if len(out) > 0 || status == "error" || after == 0 && status == "streaming" || after > next {
			if out == nil {
				out = []tunnelLogEntry{}
			}
			writeJSON(w, http.StatusOK, map[string]any{"entries": out, "next": next, "status": status, "error": errMsg, "hint": hint})
			return
		}
		select {
		case <-wake:
		case <-deadline.C:
			writeJSON(w, http.StatusOK, map[string]any{"entries": []tunnelLogEntry{}, "next": next, "status": status, "error": errMsg, "hint": hint})
			return
		case <-r.Context().Done():
			return
		}
	}
}

var tunnelLevelRank = map[string]int{"debug": 1, "info": 2, "warn": 3, "error": 4, "fatal": 5}
