package agent

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"

	"github.com/Maffewem/Orchestrator/internal/api"
)

var appSlug = regexp.MustCompile(`^[A-Za-z0-9_]{1,64}$`)

// haLogPath maps a log source to a Supervisor API path. Only these sources are read, so a request
// cannot reach any other Supervisor endpoint. "addon:self" is this add-on's own log.
func haLogPath(source string) (string, error) {
	switch source {
	case "supervisor", "core", "host", "dns", "audio", "multicast":
		return "/" + source + "/logs", nil
	}
	if slug, ok := cutPrefix(source, "addon:"); ok && appSlug.MatchString(slug) {
		return "/addons/" + slug + "/logs", nil
	}
	return "", fmt.Errorf("unknown Home Assistant log %q", source)
}

func cutPrefix(s, p string) (string, bool) {
	if len(s) > len(p) && s[:len(p)] == p {
		return s[len(p):], true
	}
	return "", false
}

// serveHALogs follows a Home Assistant log through the Supervisor's "/follow" endpoint and streams the
// text to the dashboard. Needs the Supervisor token, which only an add-on has.
func (a *Agent) serveHALogs(ctx context.Context, req api.StreamRequest) error {
	tok := supervisorToken()
	if tok == "" {
		return errors.New("this agent is not running as a Home Assistant add-on, so it cannot read the Supervisor's logs")
	}
	path, err := haLogPath(req.Container)
	if err != nil {
		return err
	}
	tail := req.Tail
	if tail <= 0 || tail > 5000 {
		tail = 200
	}
	u := "http://supervisor" + path + "/follow?" + url.Values{"no_colors": {"1"}}.Encode()
	hr, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	hr.Header.Set("Authorization", "Bearer "+tok)
	hr.Header.Set("Accept", "text/plain")
	hr.Header.Set("Range", "entries=:-"+strconv.Itoa(tail)+":")
	res, err := (&http.Client{}).Do(hr) // no overall timeout: the stream is long-lived and ends with ctx
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode/100 != 2 {
		if res.StatusCode == http.StatusForbidden || res.StatusCode == http.StatusUnauthorized {
			return fmt.Errorf("the Supervisor refused the request (%s): check the add-on has hassio_api and hassio_role: manager", res.Status)
		}
		return fmt.Errorf("the Supervisor answered %s", res.Status)
	}
	b := &batcher{}
	done := make(chan struct{})
	flushed := make(chan struct{})
	ctx2, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() { a.flushLoop(ctx2, req.ID, b, done, cancel); close(flushed) }()
	go func() { <-ctx2.Done(); res.Body.Close() }()
	_, err = io.Copy(b, res.Body)
	close(done)
	<-flushed
	if ctx2.Err() != nil {
		return nil
	}
	return err
}
