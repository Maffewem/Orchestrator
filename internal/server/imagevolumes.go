package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// The volume wizard asks which paths an image declares with VOLUME. The answer comes from the
// registry's image config, so nothing has to be pulled onto a device. Only anonymous access is
// used: private images report that they could not be read.

type imageVolumesView struct {
	Image   string   `json:"image"`
	Volumes []string `json:"volumes"`
	// Ports are the TCP ports the image declares with EXPOSE, lowest first.
	Ports []int `json:"ports"`
	// Error says why the image could not be read; empty when Volumes is the real answer.
	Error string `json:"error,omitempty"`
}

var (
	repoPattern = regexp.MustCompile(`^[a-z0-9]+([._-]+[a-z0-9]+)*(/[a-z0-9]+([._-]+[a-z0-9]+)*)*$`)
	tagPattern  = regexp.MustCompile(`^(sha256:[a-f0-9]{64}|[A-Za-z0-9_][A-Za-z0-9._-]{0,127})$`)
	hostPattern = regexp.MustCompile(`^[A-Za-z0-9.-]+(:[0-9]{1,5})?$`)
)

// parseImageRef splits an image name the way Docker does, defaulting to Docker Hub and "latest".
func parseImageRef(s string) (host, repo, ref string, err error) {
	bad := errors.New("that is not a valid image name")
	name, digest, hasDigest := strings.Cut(strings.TrimSpace(s), "@")
	ref = "latest"
	if i := strings.LastIndex(name, ":"); i > strings.LastIndex(name, "/") {
		name, ref = name[:i], name[i+1:]
	}
	if hasDigest {
		ref = digest
	}
	host, repo = "registry-1.docker.io", name
	if first, rest, ok := strings.Cut(name, "/"); ok && (strings.ContainsAny(first, ".:") || first == "localhost") {
		host, repo = first, rest
	}
	if host == "docker.io" || host == "index.docker.io" {
		host = "registry-1.docker.io"
	}
	if host == "registry-1.docker.io" && !strings.Contains(repo, "/") {
		repo = "library/" + repo
	}
	if !hostPattern.MatchString(host) || !repoPattern.MatchString(repo) || !tagPattern.MatchString(ref) {
		return "", "", "", bad
	}
	return host, repo, ref, nil
}

// registryClient only connects to public addresses, so an image name can't be used to probe the
// server's own network. A proxy set in the environment is the administrator's choice and is used as is.
func registryClient() *http.Client {
	t := http.DefaultTransport.(*http.Transport).Clone()
	probe := &http.Request{URL: &url.URL{Scheme: "https", Host: "registry-1.docker.io"}}
	if p, _ := http.ProxyFromEnvironment(probe); p == nil {
		t.Proxy = nil
		t.DialContext = (&net.Dialer{Timeout: 5 * time.Second, Control: func(_, address string, _ syscall.RawConn) error {
			h, _, err := net.SplitHostPort(address)
			if err != nil {
				return err
			}
			if ip := net.ParseIP(h); ip == nil || !ip.IsGlobalUnicast() || isPrivateIP(h) {
				return errors.New("registries on private addresses are not read")
			}
			return nil
		}}).DialContext
	}
	return &http.Client{Transport: t, Timeout: 10 * time.Second, CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if r.URL.Scheme != "https" || len(via) > 5 {
			return errors.New("registry redirect refused")
		}
		return nil
	}}
}

const manifestTypes = "application/vnd.oci.image.index.v1+json, application/vnd.docker.distribution.manifest.list.v2+json, " +
	"application/vnd.oci.image.manifest.v1+json, application/vnd.docker.distribution.manifest.v2+json"

type registrySession struct {
	client *http.Client
	base   string // https://host/v2/repo
	token  string
}

func (r *registrySession) get(ctx context.Context, url_ string, into any) error {
	for attempt := 0; ; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url_, nil)
		if err != nil {
			return err
		}
		req.Header.Set("Accept", manifestTypes)
		if r.token != "" {
			req.Header.Set("Authorization", "Bearer "+r.token)
		}
		resp, err := r.client.Do(req)
		if err != nil {
			return errors.New("the registry could not be reached")
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		resp.Body.Close()
		switch {
		case resp.StatusCode == http.StatusUnauthorized && attempt == 0:
			if err := r.authorize(ctx, resp.Header.Get("WWW-Authenticate")); err != nil {
				return err
			}
			continue
		case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusNotFound:
			return errors.New("the image was not found, or it is private")
		case resp.StatusCode == http.StatusTooManyRequests:
			return errors.New("the registry is limiting requests; try again later")
		case resp.StatusCode != http.StatusOK:
			return fmt.Errorf("the registry answered %d", resp.StatusCode)
		case err != nil:
			return errors.New("the registry's answer was cut off")
		}
		if json.Unmarshal(body, into) != nil {
			return errors.New("the registry's answer was not understood")
		}
		return nil
	}
}

// authorize fetches the anonymous pull token a registry asks for in its Bearer challenge.
func (r *registrySession) authorize(ctx context.Context, challenge string) error {
	private := errors.New("the image is private")
	scheme, params, _ := strings.Cut(challenge, " ")
	if !strings.EqualFold(scheme, "Bearer") {
		return private
	}
	values := map[string]string{}
	for _, m := range regexp.MustCompile(`(\w+)="([^"]*)"`).FindAllStringSubmatch(params, -1) {
		values[m[1]] = m[2]
	}
	u, err := url.Parse(values["realm"])
	if err != nil || u.Scheme != "https" {
		return private
	}
	q := u.Query()
	for _, k := range []string{"service", "scope"} {
		if values[k] != "" {
			q.Set(k, values[k])
		}
	}
	u.RawQuery = q.Encode()
	var out struct {
		Token       string `json:"token"`
		AccessToken string `json:"access_token"`
	}
	sub := &registrySession{client: r.client, token: ""}
	if err := sub.get(ctx, u.String(), &out); err != nil {
		return private
	}
	if r.token = out.Token; r.token == "" {
		r.token = out.AccessToken
	}
	return nil
}

func declaredVolumes(ctx context.Context, client *http.Client, image string) (volumes []string, ports []int, err error) {
	host, repo, ref, err := parseImageRef(image)
	if err != nil {
		return nil, nil, err
	}
	r := &registrySession{client: client, base: "https://" + host + "/v2/" + repo}
	type manifest struct {
		Config struct {
			Digest string `json:"digest"`
		} `json:"config"`
		Manifests []struct {
			Digest   string `json:"digest"`
			Platform struct {
				OS   string `json:"os"`
				Arch string `json:"architecture"`
			} `json:"platform"`
		} `json:"manifests"`
	}
	var m manifest
	if err := r.get(ctx, r.base+"/manifests/"+ref, &m); err != nil {
		return nil, nil, err
	}
	if len(m.Manifests) > 0 {
		// VOLUME lines rarely differ between platforms, so any Linux build will do.
		pick := ""
		for _, want := range []string{"arm64", "amd64", ""} {
			for _, c := range m.Manifests {
				if pick == "" && c.Platform.OS == "linux" && (want == "" || c.Platform.Arch == want) {
					pick = c.Digest
				}
			}
		}
		m = manifest{}
		if !tagPattern.MatchString(pick) {
			return nil, nil, errors.New("the image has no Linux build")
		}
		if err := r.get(ctx, r.base+"/manifests/"+pick, &m); err != nil {
			return nil, nil, err
		}
	}
	if !tagPattern.MatchString(m.Config.Digest) {
		return nil, nil, errors.New("this registry's image format is not supported")
	}
	var cfg struct {
		Config struct {
			Volumes map[string]struct{} `json:"Volumes"`
			Ports   map[string]struct{} `json:"ExposedPorts"`
		} `json:"config"`
	}
	if err := r.get(ctx, r.base+"/blobs/"+m.Config.Digest, &cfg); err != nil {
		return nil, nil, err
	}
	out := []string{}
	for p := range cfg.Config.Volumes {
		// A colon would break the "name:/path" volume line, and "/" can't be mounted over.
		if p = path.Clean(p); path.IsAbs(p) && p != "/" && !strings.Contains(p, ":") {
			out = append(out, p)
		}
	}
	slices.Sort(out)
	ports = []int{}
	for p := range cfg.Config.Ports {
		num, proto, _ := strings.Cut(p, "/")
		if n, err := strconv.Atoi(num); err == nil && n > 0 && n < 65536 && proto != "udp" {
			ports = append(ports, n)
		}
	}
	slices.Sort(ports)
	return out, ports, nil
}

func (s *Server) handleImageVolumes(w http.ResponseWriter, r *http.Request) {
	view := imageVolumesView{Image: strings.TrimSpace(r.URL.Query().Get("image")), Volumes: []string{}, Ports: []int{}}
	if view.Image == "" || len(view.Image) > 400 {
		writeError(w, http.StatusBadRequest, "image is required")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	volumes, ports, err := declaredVolumes(ctx, registryClient(), view.Image)
	if err != nil {
		view.Error = err.Error()
	} else {
		view.Volumes, view.Ports = volumes, ports
	}
	writeJSON(w, http.StatusOK, view)
}
