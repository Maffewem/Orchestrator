package agent

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Maffewem/Orchestrator/internal/api"
)

// Docker is a minimal Docker Engine API client using only the standard library, so the
// agent stays a small static binary that cross-compiles for any Raspberry Pi.
type Docker struct {
	client *http.Client
	base   string
	host   string
	// dial opens a raw connection to the engine, for the calls Docker upgrades (exec).
	dial func(ctx context.Context) (net.Conn, error)
}

// NewDocker connects to a Docker host such as unix:///var/run/docker.sock or tcp://host:2375.
func NewDocker(host string) (*Docker, error) {
	u, err := url.Parse(host)
	if err != nil {
		return nil, fmt.Errorf("docker host: %w", err)
	}
	switch u.Scheme {
	case "unix":
		path := u.Path
		tr := &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				var d net.Dialer
				return d.DialContext(ctx, "unix", path)
			},
		}
		dial := func(ctx context.Context) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", path)
		}
		return &Docker{client: &http.Client{Transport: tr}, base: "http://docker", host: host, dial: dial}, nil
	case "tcp", "http":
		addr := u.Host
		dial := func(ctx context.Context) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "tcp", addr)
		}
		return &Docker{client: &http.Client{}, base: "http://" + u.Host, host: host, dial: dial}, nil
	default:
		return nil, fmt.Errorf("unsupported docker host scheme %q", u.Scheme)
	}
}

type dockerError struct {
	Status  int
	Message string
}

func (e *dockerError) Error() string { return fmt.Sprintf("docker: %s (HTTP %d)", e.Message, e.Status) }

func isStatus(err error, code int) bool {
	var de *dockerError
	return errors.As(err, &de) && de.Status == code
}

func (d *Docker) request(ctx context.Context, method, path string, q url.Values, body any) (*http.Response, error) {
	var rdr io.Reader
	ctype := ""
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		rdr, ctype = bytes.NewReader(b), "application/json"
	}
	return d.do(ctx, method, path, q, rdr, ctype)
}

// do sends a request with an already-encoded body and turns HTTP errors into dockerError.
func (d *Docker) do(ctx context.Context, method, path string, q url.Values, rdr io.Reader, ctype string) (*http.Response, error) {
	u := d.base + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, u, rdr)
	if err != nil {
		return nil, err
	}
	if ctype != "" {
		req.Header.Set("Content-Type", ctype)
	}
	resp, err := d.client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		defer resp.Body.Close()
		var e struct {
			Message string `json:"message"`
		}
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		if json.Unmarshal(raw, &e) != nil || e.Message == "" {
			e.Message = strings.TrimSpace(string(raw))
		}
		return nil, &dockerError{Status: resp.StatusCode, Message: e.Message}
	}
	return resp, nil
}

func (d *Docker) call(ctx context.Context, method, path string, q url.Values, body, out any) error {
	resp, err := d.request(ctx, method, path, q, body)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if out == nil {
		io.Copy(io.Discard, resp.Body)
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

// Info summarises the engine. Errors are reported inside the result so the control plane
// can show an unhealthy engine rather than a missing one.
func (d *Docker) Info(ctx context.Context) *api.DockerInfo {
	var v struct {
		Version    string `json:"Version"`
		APIVersion string `json:"ApiVersion"`
	}
	if err := d.call(ctx, http.MethodGet, "/version", nil, nil, &v); err != nil {
		return &api.DockerInfo{Error: err.Error()}
	}
	var info struct {
		Containers        int `json:"Containers"`
		ContainersRunning int `json:"ContainersRunning"`
		Images            int `json:"Images"`
	}
	if err := d.call(ctx, http.MethodGet, "/info", nil, nil, &info); err != nil {
		return &api.DockerInfo{Version: v.Version, APIVersion: v.APIVersion, Error: err.Error()}
	}
	return &api.DockerInfo{
		Version: v.Version, APIVersion: v.APIVersion,
		ContainersRunning: info.ContainersRunning, ContainersTotal: info.Containers, Images: info.Images,
	}
}

type dockerContainer struct {
	ID      string            `json:"Id"`
	Names   []string          `json:"Names"`
	Image   string            `json:"Image"`
	ImageID string            `json:"ImageID"`
	State   string            `json:"State"`
	Status  string            `json:"Status"`
	Created int64             `json:"Created"`
	Labels  map[string]string `json:"Labels"`
	Ports   []struct {
		IP          string `json:"IP"`
		PrivatePort int    `json:"PrivatePort"`
		PublicPort  int    `json:"PublicPort"`
		Type        string `json:"Type"`
	} `json:"Ports"`
	Mounts []struct {
		Type string `json:"Type"`
		Name string `json:"Name"`
	} `json:"Mounts"`
	NetworkSettings struct {
		Networks map[string]struct {
			IPAddress  string `json:"IPAddress"`
			MacAddress string `json:"MacAddress"`
		} `json:"Networks"`
	} `json:"NetworkSettings"`
}

// namedVolumes lists the named (not bind) volumes a container mounts.
func (c dockerContainer) namedVolumes() []string {
	var out []string
	for _, m := range c.Mounts {
		if m.Type == "volume" && m.Name != "" {
			out = append(out, m.Name)
		}
	}
	return out
}

func (c dockerContainer) toAPI() api.Container {
	name := c.ID
	if len(c.Names) > 0 {
		name = strings.TrimPrefix(c.Names[0], "/")
	}
	out := api.Container{
		ID: c.ID, Name: name, Image: c.Image, State: c.State, Status: c.Status, Created: c.Created,
		Labels: c.Labels, ComposeProject: c.Labels["com.docker.compose.project"], Volumes: c.namedVolumes(),
	}
	for name, n := range c.NetworkSettings.Networks {
		if n.IPAddress != "" && name != "bridge" && name != "host" {
			out.Networks = append(out.Networks, api.ContainerNet{Name: name, IP: n.IPAddress, MAC: n.MacAddress})
		}
	}
	sort.Slice(out.Networks, func(i, j int) bool { return out.Networks[i].Name < out.Networks[j].Name })
	for _, p := range c.Ports {
		out.Ports = append(out.Ports, api.Port{IP: p.IP, PrivatePort: p.PrivatePort, PublicPort: p.PublicPort, Type: p.Type})
	}
	return out
}

func (d *Docker) listContainers(ctx context.Context, filters map[string][]string) ([]dockerContainer, error) {
	q := url.Values{"all": {"1"}}
	if filters != nil {
		f, _ := json.Marshal(filters)
		q.Set("filters", string(f))
	}
	var raw []dockerContainer
	err := d.call(ctx, http.MethodGet, "/containers/json", q, nil, &raw)
	return raw, err
}

func (d *Docker) Containers(ctx context.Context) ([]api.Container, error) {
	raw, err := d.listContainers(ctx, nil)
	if err != nil {
		return nil, err
	}
	out := make([]api.Container, 0, len(raw))
	for _, c := range raw {
		ac := c.toAPI()
		if c.State == "exited" && (strings.Contains(c.Status, "(137)") || strings.Contains(c.Status, "(143)")) {
			d.inspectExit(ctx, c.ID, &ac)
		}
		out = append(out, ac)
	}
	return out, nil
}

type exitInfo struct{ oom, stop bool }

var exitCache sync.Map // container ID + finish time -> exitInfo

// inspectExit finds out why a container exited with 137 or 143: Docker's OOMKilled flag, and whether
// Docker logged a stop or kill request in the seconds before it died. Results are cached per exit.
func (d *Docker) inspectExit(ctx context.Context, id string, out *api.Container) {
	var in struct {
		State struct {
			OOMKilled  bool   `json:"OOMKilled"`
			FinishedAt string `json:"FinishedAt"`
		} `json:"State"`
	}
	if err := d.call(ctx, http.MethodGet, "/containers/"+id+"/json", nil, nil, &in); err != nil {
		return
	}
	key := id + "|" + in.State.FinishedAt
	if v, ok := exitCache.Load(key); ok {
		x := v.(exitInfo)
		out.ExitInspected, out.OOMKilled, out.StopRequested = true, x.oom, x.stop
		return
	}
	x := exitInfo{oom: in.State.OOMKilled}
	if fin, err := time.Parse(time.RFC3339Nano, in.State.FinishedAt); err == nil && fin.Year() > 1 {
		x.stop = d.stopLogged(ctx, id, fin)
	}
	exitCache.Store(key, x)
	out.ExitInspected, out.OOMKilled, out.StopRequested = true, x.oom, x.stop
}

// stopLogged reports whether Docker's event log has a stop or kill for the container in the minute
// before it died (a stop that times out sends SIGTERM, then SIGKILL, so the exit code is 137).
func (d *Docker) stopLogged(ctx context.Context, id string, finished time.Time) bool {
	f, _ := json.Marshal(map[string][]string{"container": {id}, "type": {"container"}, "event": {"stop", "kill"}})
	q := url.Values{
		"since":   {strconv.FormatInt(finished.Add(-time.Minute).Unix(), 10)},
		"until":   {strconv.FormatInt(finished.Add(5*time.Second).Unix(), 10)},
		"filters": {string(f)},
	}
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	resp, err := d.request(cctx, http.MethodGet, "/events", q, nil)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	var ev struct {
		Action string `json:"Action"`
	}
	return json.NewDecoder(resp.Body).Decode(&ev) == nil && ev.Action != ""
}

// ContainerByName returns the ID of the container with exactly this name, or "".
func (d *Docker) ContainerByName(ctx context.Context, name string) (string, error) {
	raw, err := d.listContainers(ctx, map[string][]string{"name": {"^/" + name + "$"}})
	if err != nil || len(raw) == 0 {
		return "", err
	}
	return raw[0].ID, nil
}

func (d *Docker) Start(ctx context.Context, id string) error {
	err := d.call(ctx, http.MethodPost, "/containers/"+id+"/start", nil, nil, nil)
	if isStatus(err, http.StatusNotModified) {
		return nil
	}
	return err
}

func (d *Docker) Stop(ctx context.Context, id string) error {
	err := d.call(ctx, http.MethodPost, "/containers/"+id+"/stop", url.Values{"t": {"10"}}, nil, nil)
	if isStatus(err, http.StatusNotModified) {
		return nil
	}
	return err
}

func (d *Docker) Restart(ctx context.Context, id string) error {
	return d.call(ctx, http.MethodPost, "/containers/"+id+"/restart", url.Values{"t": {"10"}}, nil, nil)
}

func (d *Docker) Remove(ctx context.Context, id string) error {
	return d.call(ctx, http.MethodDelete, "/containers/"+id, url.Values{"force": {"1"}}, nil, nil)
}

// RemoveWithVolumes removes the container and then its named volumes. Bind mounts are never
// touched, and a volume another container (running or not) still mounts is kept. The result says
// what happened to each volume.
func (d *Docker) RemoveWithVolumes(ctx context.Context, id string) (string, error) {
	all, err := d.listContainers(ctx, nil)
	if err != nil {
		return "", err
	}
	var mine []string
	usedElsewhere := map[string]bool{}
	for _, c := range all {
		if c.ID == id {
			mine = c.namedVolumes()
			continue
		}
		for _, v := range c.namedVolumes() {
			usedElsewhere[v] = true
		}
	}
	if err := d.Remove(ctx, id); err != nil {
		return "", err
	}
	var notes []string
	for _, v := range mine {
		if usedElsewhere[v] {
			notes = append(notes, "kept volume "+v+" (another container uses it)")
			continue
		}
		if err := d.call(ctx, http.MethodDelete, "/volumes/"+url.PathEscape(v), nil, nil, nil); err != nil && !isStatus(err, http.StatusNotFound) {
			notes = append(notes, "could not delete volume "+v+": "+err.Error())
			continue
		}
		notes = append(notes, "deleted volume "+v)
	}
	return strings.Join(notes, "; "), nil
}

func (d *Docker) Rename(ctx context.Context, id, name string) error {
	return d.call(ctx, http.MethodPost, "/containers/"+id+"/rename", url.Values{"name": {name}}, nil, nil)
}

// ContainerState is the part of an inspect result deployments care about.
type ContainerState struct {
	Status     string `json:"Status"`
	Running    bool   `json:"Running"`
	Restarting bool   `json:"Restarting"`
	ExitCode   int    `json:"ExitCode"`
	Error      string `json:"Error"`
}

func (d *Docker) Inspect(ctx context.Context, id string) (ContainerState, bool, error) {
	var v struct {
		State  ContainerState `json:"State"`
		Config struct {
			Tty bool `json:"Tty"`
		} `json:"Config"`
	}
	err := d.call(ctx, http.MethodGet, "/containers/"+id+"/json", nil, nil, &v)
	return v.State, v.Config.Tty, err
}

// Logs returns the last tail lines of a container's combined output, with timestamps.
func (d *Docker) Logs(ctx context.Context, id string, tail int) (string, error) {
	_, tty, err := d.Inspect(ctx, id)
	if err != nil {
		return "", err
	}
	q := url.Values{"stdout": {"1"}, "stderr": {"1"}, "timestamps": {"1"}, "tail": {strconv.Itoa(tail)}}
	resp, err := d.request(ctx, http.MethodGet, "/containers/"+id+"/logs", q, nil)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body := io.LimitReader(resp.Body, 4<<20)
	if tty {
		b, err := io.ReadAll(body)
		return string(b), err
	}
	return demux(body)
}

// demux flattens Docker's multiplexed stdout/stderr stream (8-byte frame headers).
func demux(r io.Reader) (string, error) {
	var out strings.Builder
	hdr := make([]byte, 8)
	for {
		if _, err := io.ReadFull(r, hdr); err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
				return out.String(), nil
			}
			return out.String(), err
		}
		n := binary.BigEndian.Uint32(hdr[4:])
		if _, err := io.CopyN(&out, r, int64(n)); err != nil {
			return out.String(), nil
		}
	}
}

// splitImage separates an image reference into repository and tag for the pull API.
func splitImage(ref string) (repo, tag string) {
	if i := strings.Index(ref, "@"); i >= 0 {
		return ref, "" // pinned by digest
	}
	slash := strings.LastIndex(ref, "/")
	if colon := strings.LastIndex(ref, ":"); colon > slash {
		return ref[:colon], ref[colon+1:]
	}
	return ref, "latest"
}

// jsonStream reads a Docker progress stream, calling fn for each message.
func jsonStream(r io.Reader, fn func(msg streamMsg)) error {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		var m streamMsg
		if json.Unmarshal(sc.Bytes(), &m) != nil {
			continue
		}
		if m.Error != "" {
			return errors.New(m.Error)
		}
		fn(m)
	}
	return sc.Err()
}

type streamMsg struct {
	Stream   string `json:"stream"`
	Status   string `json:"status"`
	ID       string `json:"id"`
	Progress string `json:"progress"`
	Error    string `json:"error"`
}

// Pull pulls an image, reporting meaningful progress lines (not per-byte updates).
func (d *Docker) Pull(ctx context.Context, ref string, logf func(string)) error {
	repo, tag := splitImage(ref)
	q := url.Values{"fromImage": {repo}}
	if tag != "" {
		q.Set("tag", tag)
	}
	resp, err := d.request(ctx, http.MethodPost, "/images/create", q, nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	return jsonStream(resp.Body, func(m streamMsg) {
		if m.Status == "" || m.Progress != "" || strings.HasPrefix(m.Status, "Waiting") ||
			strings.HasPrefix(m.Status, "Downloading") || strings.HasPrefix(m.Status, "Extracting") ||
			m.Status == "Pulling fs layer" || m.Status == "Verifying Checksum" || m.Status == "Download complete" {
			return
		}
		if m.ID != "" {
			logf(m.ID + ": " + m.Status)
		} else {
			logf(m.Status)
		}
	})
}

// Build builds an image from a remote git context; the Docker engine does the clone.
// It prefers the docker CLI, which uses BuildKit (needed by most modern Dockerfiles),
// and falls back to the engine's classic builder API when no CLI is installed.
func (d *Docker) Build(ctx context.Context, remote, dockerfile, tag string, logf func(string)) error {
	if cli, err := exec.LookPath("docker"); err == nil {
		return d.buildCLI(ctx, cli, remote, dockerfile, tag, logf)
	}
	logf("docker CLI not found; using the classic builder (BuildKit-only Dockerfile features will fail)")
	return d.buildAPI(ctx, remote, dockerfile, tag, logf)
}

func (d *Docker) buildCLI(ctx context.Context, cli, remote, dockerfile, tag string, logf func(string)) error {
	args := []string{"build", "--progress=plain", "-t", tag}
	if api.LooksLikeComposeFile(dockerfile) {
		logf("Ignoring " + dockerfile + ": it is a Compose file, not a Dockerfile. Building ./Dockerfile instead.")
		dockerfile = ""
	}
	if dockerfile != "" {
		args = append(args, "-f", dockerfile)
	}
	cmd := exec.CommandContext(ctx, cli, append(args, remote)...)
	cmd.Env = append(os.Environ(), "DOCKER_HOST="+d.host, "DOCKER_BUILDKIT=1")
	return runStream(cmd, logf)
}

// runStream runs cmd, sending each line of its combined output to logf. On failure the
// last line (BuildKit's error) becomes the error.
func runStream(cmd *exec.Cmd, logf func(string)) error {
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	cmd.Stderr = cmd.Stdout // BuildKit progress goes to stderr
	if err := cmd.Start(); err != nil {
		return err
	}
	var last string
	sc := bufio.NewScanner(out)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		if line := strings.TrimRight(sc.Text(), "\r"); strings.TrimSpace(line) != "" {
			logf(line)
			last = line
		}
	}
	if err := cmd.Wait(); err != nil {
		if last != "" {
			return fmt.Errorf("%s", strings.TrimPrefix(last, "ERROR: "))
		}
		return err
	}
	return nil
}

func (d *Docker) buildAPI(ctx context.Context, remote, dockerfile, tag string, logf func(string)) error {
	q := url.Values{"remote": {remote}, "t": {tag}, "rm": {"1"}, "forcerm": {"1"}}
	if dockerfile != "" {
		q.Set("dockerfile", dockerfile)
	}
	resp, err := d.request(ctx, http.MethodPost, "/build", q, nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	return jsonStream(resp.Body, func(m streamMsg) {
		text := strings.TrimRight(m.Stream, "\n")
		if text == "" {
			text = m.Status
		}
		if strings.TrimSpace(text) != "" {
			logf(text)
		}
	})
}

// Create creates (but does not start) a container for spec named spec.Service.
func (d *Docker) Create(ctx context.Context, name string, spec api.DeploySpec, labels map[string]string) (string, error) {
	return d.CreateOn(ctx, name, spec, labels, nil)
}

// CreateOn is Create for a container with a dedicated address on a macvlan network (att != nil):
// its ports are served on that address, not published on the device.
func (d *Docker) CreateOn(ctx context.Context, name string, spec api.DeploySpec, labels map[string]string, att *attachment) (string, error) {
	exposed := map[string]struct{}{}
	bindings := map[string][]map[string]string{}
	for _, p := range spec.Ports {
		host, container, ok := strings.Cut(p, ":")
		if !ok {
			container, host = host, ""
		}
		if !strings.Contains(container, "/") {
			container += "/tcp"
		}
		exposed[container] = struct{}{}
		if host != "" {
			bindings[container] = append(bindings[container], map[string]string{"HostPort": host})
		}
	}
	all := map[string]string{}
	for k, v := range spec.Labels {
		all[k] = v
	}
	for k, v := range labels {
		all[k] = v
	}
	host := map[string]any{
		"PortBindings":  bindings,
		"RestartPolicy": map[string]any{"Name": spec.Restart, "MaximumRetryCount": maxRetries(spec)},
	}
	if spec.MemoryMB > 0 {
		host["Memory"] = int64(spec.MemoryMB) << 20
		host["MemorySwap"] = int64(spec.MemoryMB) << 20 // no swap, so the limit is real
	}
	if spec.CPUs > 0 {
		host["NanoCpus"] = int64(spec.CPUs * 1e9)
	}
	if spec.Privileged {
		host["Privileged"] = true
	}
	if len(spec.Volumes) > 0 {
		host["Binds"] = spec.Volumes
	}
	if p := spec.Protections; p != nil {
		if p.NoNewPrivileges {
			host["SecurityOpt"] = []string{"no-new-privileges"}
		}
		if p.PidsLimit > 0 {
			host["PidsLimit"] = p.PidsLimit
		}
	}
	if wantsOwnNetwork(spec) {
		name, err := d.ensureOwnNetwork(ctx, spec.Service)
		if err != nil {
			return "", err
		}
		host["NetworkMode"] = name
	}
	if spec.Network != "" {
		if err := d.ensurePrivateNetwork(ctx, spec.Network); err != nil {
			return "", err
		}
		host["NetworkMode"] = spec.Network
	}
	var netCfg map[string]any
	if att != nil {
		host["PortBindings"] = map[string][]map[string]string{}
		host["NetworkMode"] = att.Network
		netCfg = map[string]any{"EndpointsConfig": map[string]any{att.Network: map[string]any{
			"IPAMConfig": map[string]string{"IPv4Address": att.IP.String()},
			"MacAddress": att.MAC.String(),
		}}}
	}
	body := map[string]any{
		"Image":        spec.Image,
		"Env":          spec.Env,
		"Labels":       all,
		"ExposedPorts": exposed,
		"HostConfig":   host,
	}
	if len(spec.Command) > 0 {
		body["Cmd"] = spec.Command
	}
	if att != nil {
		body["NetworkingConfig"] = netCfg
		body["MacAddress"] = att.MAC.String() // older engines read it here
	}
	var out struct {
		ID string `json:"Id"`
	}
	err := d.call(ctx, http.MethodPost, "/containers/create", url.Values{"name": {name}}, body, &out)
	return out.ID, err
}

// privateNetworkPrefix names the user-defined bridge networks Orchestrator creates for features
// that need containers to reach each other by name (an AI workspace and its Docker sidecar).
const privateNetworkPrefix = "orch-ws-"

// ensurePrivateNetwork creates a private bridge network when the container asks for one that does not
// exist yet. Other network names are left to Docker, which reports a missing one itself.
func (d *Docker) ensurePrivateNetwork(ctx context.Context, name string) error {
	if !strings.HasPrefix(name, privateNetworkPrefix) {
		return nil
	}
	err := d.call(ctx, http.MethodGet, "/networks/"+url.PathEscape(name), nil, nil, nil)
	if err == nil || !isStatus(err, http.StatusNotFound) {
		return err
	}
	return d.call(ctx, http.MethodPost, "/networks/create", nil, map[string]any{
		"Name": name, "Driver": "bridge", "Labels": map[string]string{"orchestrator.managed": "true"},
	}, nil)
}

// waitRunning reports whether a container is still running after settle.
func (d *Docker) waitRunning(ctx context.Context, id string, settle time.Duration) (ContainerState, error) {
	deadline := time.Now().Add(settle)
	for {
		st, _, err := d.Inspect(ctx, id)
		if err != nil {
			return st, err
		}
		if !st.Running || st.Restarting {
			return st, nil
		}
		if time.Now().After(deadline) {
			return st, nil
		}
		select {
		case <-ctx.Done():
			return st, ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

// BuildLocal builds an image from a directory with a Dockerfile given on stdin. target
// selects a stage and tag names the result (both optional); env KEY=value pairs become
// build args. It needs the docker CLI, which BuildKit stage targeting depends on.
func (d *Docker) BuildLocal(ctx context.Context, dir, dockerfile, target, tag string, env []string, logf func(string)) error {
	cli, err := exec.LookPath("docker")
	if err != nil {
		return fmt.Errorf("the docker CLI is required on this device to build Node projects")
	}
	args := []string{"build", "--progress=plain", "-f", "-"}
	if target != "" {
		args = append(args, "--target", target)
	}
	if tag != "" {
		args = append(args, "-t", tag)
	}
	for _, e := range env {
		if k, _, ok := strings.Cut(e, "="); ok && envNameRe.MatchString(k) {
			args = append(args, "--build-arg", e)
		}
	}
	cmd := exec.CommandContext(ctx, cli, append(args, ".")...)
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader(dockerfile)
	cmd.Env = append(os.Environ(), "DOCKER_HOST="+d.host, "DOCKER_BUILDKIT=1")
	return runStream(cmd, logf)
}

// maxRetries is the retry cap, which Docker only accepts with the on-failure policy.
func maxRetries(spec api.DeploySpec) int {
	if spec.Restart != "on-failure" || spec.MaxRetries < 0 {
		return 0
	}
	return spec.MaxRetries
}
