package power

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

type assistant struct {
	base, token, problem string
	client               *http.Client
}

func newAssistant(cfg options) *assistant {
	client := &http.Client{
		Timeout:       5 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	ha := &assistant{client: client, token: strings.TrimSpace(cfg.Token)}
	address := strings.TrimSpace(cfg.URL)
	if address == "" {
		ha.problem = "setup"
		return ha
	}
	u, err := url.Parse(address)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Scheme != "http" && u.Scheme != "https" ||
		u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.HasSuffix(u.Host, ":") {
		ha.problem = "address"
		return ha
	}
	switch u.Port() {
	case "", "80", "443", "8123":
	default:
		ha.problem = "address"
		return ha
	}
	ha.base = strings.TrimRight(u.String(), "/")
	if ha.token == "" {
		ha.problem = "setup"
	}
	return ha
}

var switchID = regexp.MustCompile(`^switch\.[a-z0-9_]+$`)

type entity struct {
	ID         string `json:"entity_id"`
	State      string `json:"state"`
	Attributes struct {
		Name string `json:"friendly_name"`
	} `json:"attributes"`
}

type choice struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Keep Home Assistant errors, response bodies and credentials out of the
// browser. All paths are fixed or contain only a validated entity ID.
func (h *assistant) request(ctx context.Context, method, path string, body io.Reader) (*http.Response, string) {
	if h.problem != "" {
		return nil, h.problem
	}
	req, err := http.NewRequestWithContext(ctx, method, h.base+"/api/"+path, body)
	if err != nil {
		return nil, "address"
	}
	req.Header.Set("Authorization", "Bearer "+h.token)
	req.Header.Set("User-Agent", moduleName+"/"+moduleVersion)
	req.Header.Set("Content-Type", "application/json")
	res, err := h.client.Do(req)
	if err != nil {
		return nil, "unreachable"
	}
	if res.StatusCode == http.StatusOK {
		return res, ""
	}
	res.Body.Close()
	switch res.StatusCode {
	case http.StatusUnauthorized, http.StatusForbidden:
		return nil, "credentials"
	case http.StatusNotFound:
		if strings.HasPrefix(path, "states/") {
			return nil, "missing"
		}
	}
	return nil, "unreachable"
}

// Only the settings pane needs discovery. Stream potentially large state
// lists, discarding every unrelated domain and all other attributes.
func (h *assistant) switches(ctx context.Context) ([]choice, string) {
	res, problem := h.request(ctx, "GET", "states", nil)
	if problem != "" {
		return nil, problem
	}
	defer res.Body.Close()
	dec := json.NewDecoder(io.LimitReader(res.Body, 64<<20))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('[') {
		return nil, "unreachable"
	}
	items := []choice{}
	for dec.More() {
		var e entity
		if dec.Decode(&e) != nil {
			return nil, "unreachable"
		}
		if switchID.MatchString(e.ID) {
			items = append(items, choice{ID: e.ID, Name: strings.TrimSpace(e.Attributes.Name)})
		}
	}
	if tok, err := dec.Token(); err != nil || tok != json.Delim(']') {
		return nil, "unreachable"
	}
	return items, ""
}

func (h *assistant) state(ctx context.Context, id string) (string, string) {
	if !switchID.MatchString(id) {
		return "", "invalid"
	}
	res, problem := h.request(ctx, "GET", "states/"+id, nil)
	if problem != "" {
		return "", problem
	}
	defer res.Body.Close()
	var e entity
	if json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&e) != nil || e.ID != id {
		return "", "unreachable"
	}
	if e.State != "on" && e.State != "off" {
		return "", "unavailable"
	}
	return e.State, ""
}

// Ask for an explicit end state once. A slow relay may acknowledge a service
// call before reporting the change. Only retry the read.
func (h *assistant) set(ctx context.Context, id, target string) string {
	if !switchID.MatchString(id) || (target != "on" && target != "off") {
		return "invalid"
	}
	payload, _ := json.Marshal(map[string]string{"entity_id": id})
	res, problem := h.request(ctx, "POST", "services/switch/turn_"+target, bytes.NewReader(payload))
	if problem != "" {
		return problem
	}
	res.Body.Close()
	for i := 0; i < 6; i++ {
		if i > 0 {
			select {
			case <-ctx.Done():
				return "unconfirmed"
			case <-time.After(400 * time.Millisecond):
			}
		}
		actual, problem := h.state(ctx, id)
		if problem != "" && problem != "unavailable" && problem != "unreachable" {
			return "unconfirmed"
		}
		if actual == target {
			return ""
		}
	}
	return "unconfirmed"
}
