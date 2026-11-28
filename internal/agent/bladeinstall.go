package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/Maffewem/Orchestrator/internal/api"
)

const bladeReleaseAPI = "https://api.github.com/repos/compute-blade-community/compute-blade-agent/releases/latest"

type releaseAsset struct {
	Name   string `json:"name"`
	URL    string `json:"browser_download_url"`
	Digest string `json:"digest"` // "sha256:<hex>", reported by GitHub for every asset
	Size   int64  `json:"size"`
}

// bladeInstall installs Uptime Lab's Compute Blade agent and bladectl from the project's latest
// GitHub release. The packages are only installed when GitHub's own SHA-256 for the asset matches
// what was downloaded.
func (a *Agent) bladeInstall(ctx context.Context, c api.Command) (string, error) {
	if c.Args["confirm"] != "install" {
		return "", errors.New("not confirmed")
	}
	if runtime.GOOS != "linux" || InContainer() {
		return "", errors.New("the Compute Blade agent can only be installed by an agent running directly on the blade, not in a container")
	}
	if os.Geteuid() != 0 {
		return "", errors.New("the agent must run as root to install packages")
	}
	return installBlade(ctx, a.http, bladeReleaseAPI, runtime.GOARCH, func(name string, args ...string) (string, error) {
		out, err := exec.CommandContext(ctx, name, args...).CombinedOutput()
		return strings.TrimSpace(string(out)), err
	})
}

// installBlade is the testable core: api is the release URL, arch the Go architecture name.
func installBlade(ctx context.Context, hc *http.Client, apiURL, arch string, run func(string, ...string) (string, error)) (string, error) {
	debArch := map[string]string{"arm64": "arm64", "amd64": "amd64"}[arch]
	if debArch == "" {
		return "", fmt.Errorf("no Compute Blade package for %s", arch)
	}
	if _, err := exec.LookPath("dpkg"); err != nil {
		return "", errors.New("dpkg was not found: only Debian-based systems (such as Raspberry Pi OS) are supported")
	}
	var rel struct {
		Tag    string         `json:"tag_name"`
		Assets []releaseAsset `json:"assets"`
	}
	if err := getJSON(ctx, hc, apiURL, &rel); err != nil {
		return "", fmt.Errorf("could not read the latest release: %w", err)
	}
	pick := func(prefix string) *releaseAsset {
		for i, as := range rel.Assets {
			if strings.HasPrefix(as.Name, prefix) && strings.HasSuffix(as.Name, "_linux_"+debArch+".deb") {
				return &rel.Assets[i]
			}
		}
		return nil
	}
	// The release has a compute-blade-agent package (which includes bladectl) and a bladectl-only
	// one; the agent package is installed when it exists, else the bladectl one.
	agent, ctl := pick("compute-blade-agent"), pick("bladectl")
	if agent == nil && ctl == nil {
		var names []string
		for _, as := range rel.Assets {
			if strings.HasSuffix(as.Name, ".deb") {
				names = append(names, as.Name)
			}
		}
		return "", fmt.Errorf("release %s has no compute-blade-agent or bladectl %s package (.deb files: %s)", rel.Tag, debArch, strings.Join(names, ", "))
	}
	dir, err := os.MkdirTemp("", "blade-install")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	var files []string
	// The agent package already contains /usr/bin/bladectl, so installing the bladectl package
	// next to it fails with a file conflict: use the agent package alone when there is one.
	pkgs := []*releaseAsset{ctl}
	if agent != nil {
		pkgs = []*releaseAsset{agent}
	}
	for _, as := range pkgs {
		want, ok := strings.CutPrefix(as.Digest, "sha256:")
		if !ok || len(want) != 64 {
			return "", fmt.Errorf("GitHub gave no SHA-256 for %s, so it was not installed", as.Name)
		}
		path := filepath.Join(dir, filepath.Base(as.Name))
		if err := download(ctx, hc, as.URL, path, 200<<20, want); err != nil {
			return "", fmt.Errorf("%s: %w", as.Name, err)
		}
		files = append(files, path)
	}
	out, err := run("dpkg", append([]string{"-i"}, files...)...)
	if err != nil {
		return "", fmt.Errorf("dpkg failed: %v: %s", err, out)
	}
	if out, err := run("systemctl", "enable", "--now", "compute-blade-agent.service"); err != nil {
		return "", fmt.Errorf("installed, but the service did not start: %v: %s", err, out)
	}
	return fmt.Sprintf("Installed the Compute Blade agent %s and started it. Fan controls appear on the Thermal tab within about a minute.", rel.Tag), nil
}

func getJSON(ctx context.Context, hc *http.Client, url string, v any) error {
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s", resp.Status)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(v)
}

// download saves url to path and checks the SHA-256.
func download(ctx context.Context, hc *http.Client, url, path string, limit int64, wantSHA string) error {
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	resp, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download: %s", resp.Status)
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return err
	}
	if n > limit {
		return errors.New("download is larger than expected")
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != wantSHA {
		return fmt.Errorf("checksum mismatch (got %s)", got)
	}
	return nil
}
