package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// The guided project form can search Docker Hub. The server asks on the browser's behalf because
// Docker Hub does not allow other sites to call it.

type imageHit struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Official    bool   `json:"official,omitempty"`
	Pulls       int64  `json:"pulls,omitempty"`
}

const dockerHubURL = "https://hub.docker.com"

func searchDockerHub(ctx context.Context, client *http.Client, base, q string) ([]imageHit, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/v2/search/repositories/?page_size=12&query="+url.QueryEscape(q), nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, errors.New("Docker Hub could not be reached from the server")
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusTooManyRequests {
		return nil, errors.New("Docker Hub is limiting searches; try again in a minute")
	}
	var out struct {
		Results []struct {
			Name     string `json:"repo_name"`
			Desc     string `json:"short_description"`
			Official bool   `json:"is_official"`
			Pulls    int64  `json:"pull_count"`
		} `json:"results"`
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&out) != nil {
		return nil, errors.New("Docker Hub did not answer the search")
	}
	hits := []imageHit{}
	for _, h := range out.Results {
		name := strings.TrimPrefix(h.Name, "library/")
		if _, _, _, err := parseImageRef(name); err == nil {
			hits = append(hits, imageHit{Name: name, Description: h.Desc, Official: h.Official, Pulls: h.Pulls})
		}
	}
	return hits, nil
}

func (s *Server) handleImageSearch(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if len(q) < 2 || len(q) > 100 {
		writeError(w, http.StatusBadRequest, "search for 2 to 100 characters")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	view := struct {
		Results []imageHit `json:"results"`
		Error   string     `json:"error,omitempty"`
	}{Results: []imageHit{}}
	hits, err := searchDockerHub(ctx, registryClient(), dockerHubURL, q)
	if err != nil {
		view.Error = err.Error()
	} else {
		view.Results = hits
	}
	writeJSON(w, http.StatusOK, view)
}
