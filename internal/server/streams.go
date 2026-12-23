package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Maffewem/Orchestrator/internal/api"
	"github.com/Maffewem/Orchestrator/internal/store"
)

const (
	streamBuffer     = 2 << 20          // output kept for a browser that is catching up
	streamPollWait   = 20 * time.Second // how long a long-poll waits for news
	streamClaimWait  = 30 * time.Second // the agent must pick a stream up within this
	streamClientIdle = 60 * time.Second // no browser activity for this long ends a stream
	streamShellIdle  = 15 * time.Minute // a shell nobody types in is closed
	streamShellMax   = 8 * time.Hour    // a terminal is closed after this long however busy it is
	maxStreams       = 8                // open streams per device
	maxTerminals     = 3                // open terminals (shells and consoles) per device
	maxInputChunk    = 64 << 10         // largest piece of typed or pasted input in one request
)

// stream is one open pipe. Output is buffered with an absolute offset so the browser can
// long-poll "everything after N" and never miss or repeat bytes.
// interactive reports whether the stream is a terminal (a container shell or the device console):
// typed input is audited and an idle one is closed.
func (st *stream) interactive() bool {
	return st.Kind == api.StreamShell || st.Kind == api.StreamConsole
}

// where names what a terminal is attached to, for the audit trail.
func (st *stream) where() string {
	if st.Kind == api.StreamConsole {
		return "on the device"
	}
	return "in " + st.Container
}

type stream struct {
	api.StreamRequest
	deviceID string
	user     string

	mu         sync.Mutex
	out        []byte
	base       int64 // offset of out[0]
	in         []byte
	cols, rows int
	resized    bool
	closed     bool
	errMsg     string
	claimed    bool
	created    time.Time
	lastClient time.Time
	lastInput  time.Time
	wake       chan struct{}

	// Audit trail for shells: what was typed, a line at a time. Input typed at a password
	// prompt is recorded as hidden.
	line   []byte
	esc    bool
	tail   string
	secret bool
	cut    bool // the current line passed maxAuditLine and the rest is not recorded

	onEnd   func(*stream) // called once when the stream ends; set by the hub
	ended   bool
	endedAt time.Time
	typed   int // lines audited, for the end-of-session note
}

const maxAuditLine = 512

// auditInput folds typed bytes into command lines and returns each finished one. Callers hold mu.
func (st *stream) auditInput(data []byte) []string {
	var done []string
	for _, b := range data {
		switch {
		case st.esc:
			// Arrow keys and friends: ESC [ A. The sequence ends at the first letter or ~.
			if (b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z') || b == '~' {
				st.esc = false
			}
		case b == 0x1b:
			st.esc = true
		case b == '\r' || b == '\n':
			if len(st.line) > 0 {
				st.typed++
				if st.secret {
					done = append(done, "[hidden input]")
				} else {
					l := string(st.line)
					if st.cut {
						l += " [truncated]"
					}
					done = append(done, l)
				}
			}
			st.line, st.secret, st.cut = st.line[:0], false, false
		case b == 0x7f || b == 0x08:
			if n := len(st.line); n > 0 {
				st.line = st.line[:n-1]
			}
		case b == 0x03 || b == 0x15: // Ctrl-C, Ctrl-U: the line is thrown away
			st.line, st.cut = st.line[:0], false
		case b >= 0x20 && len(st.line) < maxAuditLine:
			st.line = append(st.line, b)
		case b >= 0x20:
			st.cut = true
		}
	}
	return done
}

// noteOutput watches the end of the output for a password prompt, so what is typed next is
// not written to the audit log. Callers hold mu.
func (st *stream) noteOutput(data []byte) {
	st.tail += strings.ToLower(string(data))
	if len(st.tail) > 80 {
		st.tail = st.tail[len(st.tail)-80:]
	}
	t := strings.TrimRight(st.tail, " \r\n")
	if strings.HasSuffix(t, ":") && (strings.Contains(t, "password") || strings.Contains(t, "passphrase") || strings.Contains(t, "token")) {
		st.secret = true
	}
}

func (st *stream) signal() {
	close(st.wake)
	st.wake = make(chan struct{})
}

// finish ends the stream (idempotent). Callers hold mu.
func (st *stream) finish(msg string) {
	if st.closed {
		return
	}
	st.closed, st.errMsg = true, msg
	st.endedAt = time.Now()
	st.signal()
	if st.onEnd != nil && !st.ended {
		st.ended = true
		go st.onEnd(st)
	}
}

// expire closes the stream when nobody is using it. Callers hold mu.
func (st *stream) expire(now time.Time) {
	switch {
	case st.closed:
	case !st.claimed && now.Sub(st.created) > streamClaimWait:
		st.finish("the device's agent did not answer. Update it from the Updates page if it is old.")
	case now.Sub(st.lastClient) > streamClientIdle:
		st.finish("")
	case st.interactive() && now.Sub(st.lastInput) > streamShellIdle:
		st.finish("the shell was closed after 15 minutes without input")
	case st.interactive() && now.Sub(st.created) > streamShellMax:
		st.finish("the shell was closed after 8 hours; open a new one")
	}
}

type streamHub struct {
	onEnd   func(*stream)
	mu      sync.Mutex
	streams map[string]*stream
	wake    chan struct{} // closed when a new stream is waiting for an agent
}

func newStreamHub() *streamHub {
	return &streamHub{streams: map[string]*stream{}, wake: make(chan struct{})}
}

func (h *streamHub) get(id string) *stream {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.streams[id]
}

// open registers a stream, dropping dead ones first. It fails when the device is at its limit.
func (h *streamHub) open(req api.StreamRequest, deviceID, user string) (*stream, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	now := time.Now()
	live, terminals := 0, 0
	for id, st := range h.streams {
		st.mu.Lock()
		st.expire(now)
		dead := st.closed && now.Sub(st.lastClient) > 2*time.Minute
		if !st.closed && st.deviceID == deviceID {
			live++
			if st.interactive() {
				terminals++
			}
		}
		st.mu.Unlock()
		if dead {
			delete(h.streams, id)
		}
	}
	if live >= maxStreams {
		return nil, fmt.Errorf("too many open streams on this device (limit %d); close one first", maxStreams)
	}
	if terminals >= maxTerminals && (req.Kind == api.StreamShell || req.Kind == api.StreamConsole) {
		return nil, fmt.Errorf("too many terminals open on this device (limit %d); close one first", maxTerminals)
	}
	st := &stream{onEnd: h.onEnd, StreamRequest: req, deviceID: deviceID, user: user, created: now, lastClient: now, lastInput: now,
		wake: make(chan struct{}), cols: req.Cols, rows: req.Rows}
	h.streams[req.ID] = st
	close(h.wake)
	h.wake = make(chan struct{})
	return st, nil
}

// claim returns the device's streams the agent has not seen yet, waiting for one if needed.
func (h *streamHub) claim(ctx context.Context, deviceID string) []api.StreamRequest {
	timer := time.NewTimer(streamPollWait)
	defer timer.Stop()
	for {
		h.mu.Lock()
		var out []api.StreamRequest
		for _, st := range h.streams {
			st.mu.Lock()
			if st.deviceID == deviceID && !st.claimed && !st.closed {
				st.claimed = true
				out = append(out, st.StreamRequest)
			}
			st.mu.Unlock()
		}
		wake := h.wake
		h.mu.Unlock()
		if len(out) > 0 {
			return out
		}
		select {
		case <-wake:
		case <-timer.C:
			return nil
		case <-ctx.Done():
			return nil
		}
	}
}

// --- browser side ---

// streamFor loads a stream for a signed-in user. A shell needs an administrator.
func (s *Server) streamFor(w http.ResponseWriter, r *http.Request) (*stream, bool) {
	st := s.streams.get(r.PathValue("id"))
	if st == nil {
		writeError(w, http.StatusNotFound, "no such stream (it may have ended)")
		return nil, false
	}
	if st.interactive() {
		if id := identityFrom(r); id == nil || store.RoleRank(id.Role) < store.RoleRank(store.RoleAdmin) {
			writeError(w, http.StatusForbidden, "only administrators can use a shell or the console")
			return nil, false
		}
		// A terminal belongs to the person who opened it. Another administrator may close it
		// but not read or type into it.
		if r.Method != http.MethodDelete && actorName(r) != st.user {
			writeError(w, http.StatusForbidden, "this terminal was opened by "+st.user)
			return nil, false
		}
	}
	return st, true
}

// handleOpenStream starts live logs (operator) or a shell (administrator) on a container.
func (s *Server) handleOpenStream(w http.ResponseWriter, r *http.Request) {
	d, ok := s.lookupDevice(w, r)
	if !ok {
		return
	}
	var req struct {
		Kind      string `json:"kind"`
		Container string `json:"container"`
		Tail      int    `json:"tail"`
		Cols      int    `json:"cols"`
		Rows      int    `json:"rows"`
	}
	if !decode(w, r, &req) {
		return
	}
	id := identityFrom(r)
	switch req.Kind {
	case api.StreamLogs:
	case api.StreamHALogs:
		// Handled below: operator for most sources, administrator for the host and other apps.
	case api.StreamShell, api.StreamConsole:
		if id == nil || store.RoleRank(id.Role) < store.RoleRank(store.RoleAdmin) {
			writeError(w, http.StatusForbidden, "only administrators can open a shell or the device console")
			return
		}
	default:
		writeError(w, http.StatusBadRequest, "kind must be logs, halogs, shell or console")
		return
	}
	if !hasCap(d, api.CapStream) {
		writeError(w, http.StatusConflict, errAgentTooOld(d, "live logs and shells").Error())
		return
	}
	if req.Kind == api.StreamHALogs {
		s.openHALogs(w, r, d, req.Container, req.Tail)
		return
	}
	if req.Kind == api.StreamConsole {
		// A terminal on the device itself, not in a container.
		if !hasCap(d, api.CapConsole) {
			writeError(w, http.StatusConflict, errAgentTooOld(d, "the device console").Error())
			return
		}
		if d.Offline || time.Since(d.LastSeen) > s.offlineAfter() {
			writeError(w, http.StatusConflict, d.Name+" is offline")
			return
		}
		cols, rows := min(max(req.Cols, 20), 500), min(max(req.Rows, 5), 200)
		who := actorName(r)
		st, err := s.streams.open(api.StreamRequest{ID: newStreamID(), Kind: api.StreamConsole, Cols: cols, Rows: rows}, d.ID, who)
		if err != nil {
			writeError(w, http.StatusTooManyRequests, err.Error())
			return
		}
		s.event(r.Context(), d.ID, "warning", "console.opened", fmt.Sprintf("%s opened a root console on %s", who, d.Name))
		writeJSON(w, http.StatusCreated, map[string]string{"id": st.ID})
		return
	}
	var target *api.Container
	for i := range d.Containers {
		if c := &d.Containers[i]; c.ID == req.Container || c.Name == req.Container {
			target = c
		}
	}
	if target == nil {
		writeError(w, http.StatusNotFound, "that device has no such container")
		return
	}
	if !mayUseHostAccess(r) && ownContainer(target.Name, target.Volumes) {
		writeError(w, http.StatusForbidden, errOwnContainer)
		return
	}
	if req.Kind == api.StreamShell && (d.Offline || time.Since(d.LastSeen) > s.offlineAfter()) {
		writeError(w, http.StatusConflict, d.Name+" is offline")
		return
	}
	if req.Kind == api.StreamShell && target.State != "running" {
		writeError(w, http.StatusConflict, target.Name+" is not running, so there is nothing to open a shell in")
		return
	}
	if req.Tail <= 0 || req.Tail > 5000 {
		req.Tail = 200
	}
	if req.Cols < 20 || req.Cols > 500 {
		req.Cols = 80
	}
	if req.Rows < 5 || req.Rows > 200 {
		req.Rows = 24
	}
	who := "token"
	if id != nil {
		who = id.Name
	}
	st, err := s.streams.open(api.StreamRequest{ID: newStreamID(), Kind: req.Kind, Container: target.ID, Tail: req.Tail, Cols: req.Cols, Rows: req.Rows}, d.ID, who)
	if err != nil {
		writeError(w, http.StatusTooManyRequests, err.Error())
		return
	}
	if req.Kind == api.StreamShell {
		s.event(r.Context(), d.ID, "warning", "shell.opened", fmt.Sprintf("%s opened a shell in %s on %s", who, target.Name, d.Name))
	}
	writeJSON(w, http.StatusCreated, map[string]string{"id": st.ID})
}

// handleStreamOutput long-polls for output after ?from=N.
func (s *Server) handleStreamOutput(w http.ResponseWriter, r *http.Request) {
	st, ok := s.streamFor(w, r)
	if !ok {
		return
	}
	from, _ := strconv.ParseInt(r.URL.Query().Get("from"), 10, 64)
	timer := time.NewTimer(streamPollWait)
	defer timer.Stop()
	for {
		st.mu.Lock()
		st.lastClient = time.Now()
		st.expire(st.lastClient)
		end := st.base + int64(len(st.out))
		if from < st.base {
			from = st.base
		}
		if from < end || st.closed {
			resp := api.StreamOutput{Data: append([]byte(nil), st.out[from-st.base:]...), Closed: st.closed, Error: st.errMsg}
			st.mu.Unlock()
			writeJSON(w, http.StatusOK, map[string]any{"data": resp.Data, "next": end, "closed": resp.Closed, "error": resp.Error})
			return
		}
		wake := st.wake
		st.mu.Unlock()
		select {
		case <-wake:
		case <-timer.C:
			writeJSON(w, http.StatusOK, map[string]any{"data": []byte{}, "next": end})
			return
		case <-r.Context().Done():
			return
		}
	}
}

// handleStreamInput passes keystrokes (and a new window size) to a shell.
func (s *Server) handleStreamInput(w http.ResponseWriter, r *http.Request) {
	st, ok := s.streamFor(w, r)
	if !ok {
		return
	}
	if !st.interactive() {
		writeError(w, http.StatusBadRequest, "only shells take input")
		return
	}
	var in api.StreamInput
	if !decode(w, r, &in) {
		return
	}
	if len(in.Data) > maxInputChunk {
		writeError(w, http.StatusRequestEntityTooLarge, "too much input in one go; paste in smaller pieces")
		return
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.closed {
		writeError(w, http.StatusGone, "the shell has ended")
		return
	}
	now := time.Now()
	st.lastClient = now
	if len(in.Data) > 0 {
		st.lastInput = now
		if len(st.in)+len(in.Data) > 1<<20 {
			writeError(w, http.StatusRequestEntityTooLarge, "too much input at once")
			return
		}
		st.in = append(st.in, in.Data...)
		for _, l := range st.auditInput(in.Data) {
			s.event(r.Context(), st.deviceID, "info", "shell.input", fmt.Sprintf("%s ran %s: %s", st.user, st.where(), l))
		}
	}
	if in.Cols > 0 && in.Rows > 0 {
		in.Cols, in.Rows = min(in.Cols, 500), min(in.Rows, 200) // the same limits as on opening
	}
	if in.Cols > 0 && in.Rows > 0 && (in.Cols != st.cols || in.Rows != st.rows) {
		st.cols, st.rows, st.resized = in.Cols, in.Rows, true
	}
	st.signal()
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleCloseStream(w http.ResponseWriter, r *http.Request) {
	st, ok := s.streamFor(w, r)
	if !ok {
		return
	}
	st.mu.Lock()
	st.finish("")
	st.mu.Unlock()
	w.WriteHeader(http.StatusNoContent)
}

// --- agent side ---

// handleAgentStreamPoll hands the agent the streams it should open.
func (s *Server) handleAgentStreamPoll(w http.ResponseWriter, r *http.Request) {
	d := deviceFrom(r)
	claimed := s.streams.claim(r.Context(), d.ID)
	if s.identity != nil {
		for i := range claimed {
			claimed[i].Sig = api.SignText(s.identity, api.StreamSigningText(d.ID, claimed[i]))
		}
	}
	writeJSON(w, http.StatusOK, api.StreamPoll{Streams: claimed})
}

func (s *Server) agentStream(w http.ResponseWriter, r *http.Request) (*stream, bool) {
	st := s.streams.get(r.PathValue("id"))
	if st == nil || st.deviceID != deviceFrom(r).ID {
		writeError(w, http.StatusNotFound, "no such stream")
		return nil, false
	}
	return st, true
}

// handleAgentStreamOutput appends the container's output. The reply says whether to go on.
func (s *Server) handleAgentStreamOutput(w http.ResponseWriter, r *http.Request) {
	st, ok := s.agentStream(w, r)
	if !ok {
		return
	}
	var out api.StreamOutput
	if !decode(w, r, &out) {
		return
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	st.expire(time.Now())
	if !st.closed {
		st.out = append(st.out, out.Data...)
		if st.interactive() {
			st.noteOutput(out.Data)
		}
		if over := len(st.out) - streamBuffer; over > 0 {
			st.out = st.out[over:]
			st.base += int64(over)
		}
		if out.Closed {
			st.finish(out.Error)
		}
		st.signal()
	}
	writeJSON(w, http.StatusOK, map[string]bool{"closed": st.closed})
}

// handleAgentStreamInput long-polls for keystrokes and resizes to deliver to the container.
func (s *Server) handleAgentStreamInput(w http.ResponseWriter, r *http.Request) {
	st, ok := s.agentStream(w, r)
	if !ok {
		return
	}
	timer := time.NewTimer(streamPollWait)
	defer timer.Stop()
	for {
		st.mu.Lock()
		st.expire(time.Now())
		if len(st.in) > 0 || st.resized || st.closed {
			in := api.StreamInput{Data: st.in, Closed: st.closed}
			if st.resized {
				in.Cols, in.Rows = st.cols, st.rows
			}
			st.in, st.resized = nil, false
			st.mu.Unlock()
			writeJSON(w, http.StatusOK, in)
			return
		}
		wake := st.wake
		st.mu.Unlock()
		select {
		case <-wake:
		case <-timer.C:
			writeJSON(w, http.StatusOK, api.StreamInput{})
			return
		case <-r.Context().Done():
			return
		}
	}
}

func newStreamID() string {
	b := make([]byte, 12)
	rand.Read(b)
	return "str_" + hex.EncodeToString(b)
}

// auditEnd records that a terminal has ended, with how long it lasted and how many lines
// were typed. A line left half typed is recorded as such.
func (s *Server) auditEnd(st *stream) {
	if !st.interactive() {
		return
	}
	st.mu.Lock()
	pending := ""
	if len(st.line) > 0 && !st.secret {
		pending = string(st.line)
	}
	msg := fmt.Sprintf("%s's terminal %s ended after %s (%d lines typed)", st.user, st.where(),
		st.endedAt.Sub(st.created).Round(time.Second), st.typed)
	if st.errMsg != "" {
		msg += ": " + st.errMsg
	}
	if pending != "" {
		msg += "; unfinished line: " + pending
	}
	dev := st.deviceID
	st.mu.Unlock()
	name := "shell.closed"
	if st.Kind == api.StreamConsole {
		name = "console.closed"
	}
	s.event(context.Background(), dev, "info", name, msg)
}

// haLogSources are the Home Assistant logs the dashboard may follow. The host journal and other
// apps' logs can hold more sensitive detail than Home Assistant's own, so they need an administrator.
var haLogSources = map[string]bool{"supervisor": false, "core": false, "dns": false, "audio": false, "multicast": false, "addon:self": false, "host": true}

var haAppSlug = regexp.MustCompile(`^[A-Za-z0-9_]{1,64}$`)

// openHALogs starts a live Home Assistant log on a monitor-only device running the add-on.
func (s *Server) openHALogs(w http.ResponseWriter, r *http.Request, d *store.Device, source string, tail int) {
	adminOnly, known := haLogSources[source]
	if slug, ok := strings.CutPrefix(source, "addon:"); !known && ok && haAppSlug.MatchString(slug) {
		adminOnly, known = true, true
	}
	if !known {
		writeError(w, http.StatusBadRequest, "unknown Home Assistant log source")
		return
	}
	id := identityFrom(r)
	if adminOnly && (id == nil || store.RoleRank(id.Role) < store.RoleRank(store.RoleAdmin)) {
		writeError(w, http.StatusForbidden, "only administrators can read the host log or another app's log")
		return
	}
	if !hasCap(d, api.CapHALogs) {
		writeError(w, http.StatusConflict, d.Name+" is not running the Home Assistant add-on, or it needs updating, so it cannot read Home Assistant logs")
		return
	}
	if d.Offline || time.Since(d.LastSeen) > s.offlineAfter() {
		writeError(w, http.StatusConflict, d.Name+" is offline")
		return
	}
	if tail <= 0 || tail > 5000 {
		tail = 200
	}
	who := actorName(r)
	st, err := s.streams.open(api.StreamRequest{ID: newStreamID(), Kind: api.StreamHALogs, Container: source, Tail: tail}, d.ID, who)
	if err != nil {
		writeError(w, http.StatusTooManyRequests, err.Error())
		return
	}
	s.event(r.Context(), d.ID, "info", "halogs.opened", fmt.Sprintf("%s followed the Home Assistant %s log on %s", who, source, d.Name))
	writeJSON(w, http.StatusCreated, map[string]string{"id": st.ID})
}
