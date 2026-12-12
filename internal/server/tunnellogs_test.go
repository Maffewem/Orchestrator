package server

import (
	"bufio"
	"context"
	"crypto/sha1"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// fakeMgmt answers the websocket handshake and sends one batch of logs after start_streaming.
func fakeMgmt(t *testing.T, gotToken *string) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*gotToken = r.URL.Query().Get("access_token")
		if *gotToken != "mgmt-token" {
			http.Error(w, "bad token", http.StatusForbidden)
			return
		}
		sum := sha1.Sum([]byte(r.Header.Get("Sec-WebSocket-Key") + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
		conn, rw, _ := w.(http.Hijacker).Hijack()
		defer conn.Close()
		rw.WriteString("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: " + base64.StdEncoding.EncodeToString(sum[:]) + "\r\n\r\n")
		rw.Flush()
		// read the masked start_streaming frame
		br := bufio.NewReader(rw)
		h := make([]byte, 2)
		io.ReadFull(br, h)
		n := int(h[1] & 0x7f)
		rest := make([]byte, 4+n)
		io.ReadFull(br, rest)
		msg, _ := json.Marshal(map[string]any{"type": "logs", "logs": []map[string]any{
			{"time": "2026-12-12T18:39:47Z", "level": "info", "event": "http", "message": "GET https://home.example/x", "fields": map[string]any{"originService": "http://192.168.0.63:8123"}},
			{"time": "2026-12-12T18:39:48Z", "level": "error", "event": "cloudflared", "message": "boom"},
		}})
		hdr := []byte{0x81}
		if len(msg) < 126 {
			hdr = append(hdr, byte(len(msg)))
		} else {
			hdr = append(hdr, 126, byte(len(msg)>>8), byte(len(msg)))
		}
		conn.Write(append(hdr, msg...))
		time.Sleep(2 * time.Second)
	}))
}

func TestTunnelLogs(t *testing.T) {
	var tok string
	mgmt := fakeMgmt(t, &tok)
	defer mgmt.Close()
	cf := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/accounts/acct/cfd_tunnel/t1/management" {
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
		json.NewEncoder(w).Encode(map[string]any{"success": true, "result": "mgmt-token"})
	}))
	defer cf.Close()

	h := newHarness(t)
	ctx := context.Background()
	h.srv.cloudflareAPI, h.srv.cfMgmtURL = cf.URL, mgmt.URL
	reg := h.register("pi-a")
	var out struct {
		Entries []tunnelLogEntry `json:"entries"`
		Next    int64            `json:"next"`
		Status  string           `json:"status"`
		Error   string           `json:"error"`
	}
	url := "/api/devices/" + reg.DeviceID + "/tunnel/logs"
	if code := h.do("GET", url, adminToken, nil, &out); code != http.StatusConflict {
		t.Fatalf("no tunnel: %d", code)
	}
	b64 := base64.StdEncoding.EncodeToString([]byte(`{"a":"acct","t":"t1"}`))
	h.srv.saveTunnelConfig(ctx, reg.DeviceID, &tunnelConfig{Token: b64})

	// No Cloudflare token yet: a clear error.
	h.do("GET", url, adminToken, nil, &out)
	if out.Status != "error" || out.Error == "" {
		t.Fatalf("want error, got %+v", out)
	}
	h.srv.store.SetSetting(ctx, settingCloudflareToken, "cf")
	h.srv.tunnelLogs.get(reg.DeviceID).failed = time.Time{}

	for i := 0; i < 20 && len(out.Entries) == 0; i++ {
		h.do("GET", url, adminToken, nil, &out)
		time.Sleep(50 * time.Millisecond)
	}
	if len(out.Entries) != 2 || out.Entries[0].Event != "http" || out.Entries[0].Message != "GET https://home.example/x" {
		t.Fatalf("entries: %+v status=%s err=%s", out.Entries, out.Status, out.Error)
	}
	var raw map[string]any
	json.Unmarshal(out.Entries[0].Raw, &raw)
	if raw["fields"].(map[string]any)["originService"] != "http://192.168.0.63:8123" {
		t.Fatalf("raw: %v", raw)
	}
	// filters
	h.do("GET", url+"?level=error", adminToken, nil, &out)
	if len(out.Entries) != 1 || out.Entries[0].Message != "boom" {
		t.Fatalf("level filter: %+v", out.Entries)
	}
	h.do("GET", url+"?event=http", adminToken, nil, &out)
	if len(out.Entries) != 1 || out.Entries[0].Level != "info" {
		t.Fatalf("event filter: %+v", out.Entries)
	}
	// operators may read; viewers may not
	if h.srv.store != nil {
		if code := h.do("GET", url, "", nil, nil); code != http.StatusUnauthorized {
			t.Fatalf("anonymous: %d", code)
		}
	}
}
