package power

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"testing/synctest"

	"github.com/prusa3d/prusa-connect/sdk/accessapi"
	"github.com/prusa3d/prusa-connect/sdk/deviceapi"
	"github.com/prusa3d/prusa-connect/sdk/routesapi"
)

type testHost struct {
	admin, operate bool
	denied         bool
	fleet          []deviceapi.Device
	current        *deviceapi.Job
	jobsErr        error
	events         []string
}

const caller = "user:operator"

func (h *testHost) List(_ context.Context, p deviceapi.ListParams) (deviceapi.Page, error) {
	if p.Principal != caller {
		return deviceapi.Page{}, errors.New("missing user")
	}
	var visible []deviceapi.Device
	for _, d := range h.fleet {
		if !d.Retired && d.ID != "private" {
			visible = append(visible, d)
		}
	}
	// One printer per page forces the implementation to follow offsets.
	return deviceapi.Page{Items: visible[p.Offset:min(p.Offset+1, len(visible))], Total: len(visible)}, nil
}

func (h *testHost) Get(_ context.Context, p deviceapi.GetParams) (deviceapi.Device, error) {
	for _, d := range h.fleet {
		if p.Principal == caller && p.ID == d.ID && d.ID != "private" {
			return d, nil
		}
	}
	return deviceapi.Device{}, errors.New("hidden")
}

func (h *testHost) Jobs(_ context.Context, p deviceapi.JobsParams) (deviceapi.Jobs, error) {
	if p.Principal != caller || p.ID != "one" {
		return deviceapi.Jobs{}, errors.New("wrong printer or principal")
	}
	return deviceapi.Jobs{Current: h.current}, h.jobsErr
}

func (h *testHost) Check(_ context.Context, p accessapi.CheckParams) (accessapi.Decision, error) {
	if p.Subject != caller || h.denied {
		return accessapi.Decision{}, errors.New("access unavailable")
	}
	admin := p.Action == "configure_resource" && p.ObjectType == "resource_kind" && p.ObjectID == "sink" && h.admin
	operate := p.Action == "operate" && p.ObjectType == "device" && p.ObjectID == "one" && h.operate
	return accessapi.Decision{Allowed: admin || operate}, nil
}

type transport func(*http.Request) *http.Response

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r), nil }
func answer(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}
}

type fixture struct {
	*service
	host            *testHost
	dir             string
	mu              sync.Mutex
	reads, commands []string
	state           string
	delay           int
}

func demo(t *testing.T) *fixture {
	t.Helper()
	host := &testHost{admin: true, operate: true, fleet: []deviceapi.Device{
		{Kind: "printer", ID: "one", Name: "CORE One", Connected: true, State: map[string]json.RawMessage{
			"/state": json.RawMessage(`"IDLE"`), "/tools/0/nozzle_temp": json.RawMessage("50"),
		}},
		{Kind: "printer", ID: "two", Name: "XL"},
		{Kind: "printer", ID: "private"},
		{Kind: "printer", ID: "old", Retired: true},
		{Kind: "camera", ID: "camera"},
	}}
	dir := t.TempDir()
	ha := newAssistant(options{URL: "https://ha.example/house/", Token: "private-token"})
	store, err := openMappings(dir, ha.base)
	if err != nil {
		t.Fatal(err)
	}
	s := &service{ha: ha, store: store, devices: host, access: host, notify: func(_ context.Context, e string) { host.events = append(host.events, e) }}
	f := &fixture{service: s, host: host, dir: dir, state: "on"}
	ha.client.Transport = transport(func(r *http.Request) *http.Response {
		f.mu.Lock()
		defer f.mu.Unlock()
		if r.Header.Get("Authorization") != "Bearer private-token" || r.URL.Host != "ha.example" || !strings.HasPrefix(r.URL.Path, "/house/api/") {
			t.Error("unexpected Home Assistant destination or credentials")
		}
		path := strings.TrimPrefix(r.URL.Path, "/house/api/")
		if r.Method == "GET" {
			f.reads = append(f.reads, path)
			if path == "states" {
				return answer(200, `[
                    {"entity_id":"light.garage","state":"on"},
                    {"entity_id":"switch.a","state":"on","attributes":{"friendly_name":"Printer outlet","private":"secret-value"}},
                    {"entity_id":"sensor.watts","state":"30"},
                    {"entity_id":"switch.b","state":"off"},
                    {"entity_id":"switch.bad/../fan"},
                    {"entity_id":"switch.broken","state":"unavailable"}
                ]`)
			}
			id := strings.TrimPrefix(path, "states/")
			switch id {
			case "switch.a", "switch.b":
				if len(f.commands) > 0 && f.delay > 0 {
					f.delay--
					return answer(200, `{"entity_id":"switch.a","state":"on"}`)
				}
				return answer(200, fmt.Sprintf(`{"entity_id":%q,"state":%q}`, id, f.state))
			case "switch.broken":
				return answer(200, `{"entity_id":"switch.broken","state":"unavailable"}`)
			default:
				return answer(404, "")
			}
		}
		data, _ := io.ReadAll(r.Body)
		f.commands = append(f.commands, r.Method+" "+path+" "+string(data))
		f.state = strings.TrimPrefix(path, "services/switch/turn_")
		return answer(200, "[]")
	})
	return f
}

func (f *fixture) request(t *testing.T, method, path, body string, want int) string {
	t.Helper()
	r, err := (routesapi.Request{Method: method, Path: path, Body: []byte(body), Principal: caller}).HTTP(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	f.routes().ServeHTTP(w, r)
	got := w.Body.String()
	if w.Code != want || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("%s %s: got %d %s, want %d", method, path, w.Code, got, want)
	}
	if strings.Contains(got, "private-token") || strings.Contains(got, "secret-value") {
		t.Fatal("secret in response")
	}
	return got
}

func (f *fixture) assign(t *testing.T, id, entity, rev string, want int) string {
	t.Helper()
	return f.request(t, "PUT", "/mappings/"+id, fmt.Sprintf(`{"entity":%q,"revision":%q}`, entity, rev), want)
}

func (f *fixture) seed(t *testing.T, id, entity string) assignment {
	t.Helper()
	a, problem := f.store.save(id, f.store.snapshot(id)[id].Revision, entity)
	if problem != "" {
		t.Fatal(problem)
	}
	return a
}

func (f *fixture) changePower(t *testing.T, rev, target string, want int) string {
	t.Helper()
	return f.request(t, "POST", "/power/one", fmt.Sprintf(`{"revision":%q,"target":%q}`, rev, target), want)
}

func TestDiscoveryAndAssignments(t *testing.T) {
	f := demo(t)
	if _, err := routesapi.ParseFragment(spec); err != nil {
		t.Fatal(err)
	}
	var catalog struct {
		Printers []printerRow
		Switches []choice
	}
	data := f.request(t, "GET", "/switches", "", 200)
	if err := json.Unmarshal([]byte(data), &catalog); err != nil {
		t.Fatal(err)
	}
	if len(catalog.Printers) != 2 || len(catalog.Switches) != 3 || catalog.Switches[0].Name != "Printer outlet" || catalog.Switches[1].ID != "switch.b" {
		t.Fatal(data)
	}
	first, second := catalog.Printers[0].Revision, catalog.Printers[1].Revision
	if first == "" || second == "" || first == second {
		t.Fatal("unassigned rows need separate revisions")
	}
	f.assign(t, "one", "switch.a", first, 200)
	a := f.store.snapshot()["one"]
	if a.Revision == "" {
		t.Fatal("missing mapping revision")
	}
	if got := f.assign(t, "two", "switch.a", second, 409); !strings.Contains(got, `"assigned"`) {
		t.Fatal(got)
	}
	f.assign(t, "one", "switch.b", first, 409)
	f.assign(t, "two", "switch.broken", second, 200)
	for _, id := range []string{"private", "old", "camera", "absent"} {
		f.assign(t, id, "switch.b", "", 404)
	}
	for _, entity := range []string{"switch.unknown", "switch.a/../b", "input_boolean.b", "light.garage"} {
		f.assign(t, "one", entity, a.Revision, 409)
	}
	f.request(t, "PUT", "/mappings/one", fmt.Sprintf(`{"revision":%q}`, a.Revision), 400)
	reopened, err := openMappings(f.dir, f.ha.base)
	if err != nil || reopened.snapshot()["one"] != a {
		t.Fatal("lost existing mapping", err)
	}
	other, err := openMappings(f.dir, "https://different.example")
	if err != nil || len(other.snapshot()) != 0 {
		t.Fatal("assignment crossed HA instances")
	}
	raw, _ := os.ReadFile(f.store.file)
	if strings.Contains(string(raw), "private-token") {
		t.Fatal("token persisted in mapping")
	}
	var cleared assignment
	if err := json.Unmarshal([]byte(f.assign(t, "one", "", a.Revision, 200)), &cleared); err != nil {
		t.Fatal(err)
	}
	if cleared.Entity != "" || cleared != f.store.snapshot("one")["one"] {
		t.Fatal("cleared row does not match the next settings read")
	}
	f.assign(t, "one", "switch.a", first, 409)
	f.assign(t, "one", "switch.a", "", 409)
	f.assign(t, "one", "switch.a", cleared.Revision, 200)
	f.changePower(t, a.Revision, "off", 409)
	if len(f.commands) != 0 || len(f.host.events) != 4 {
		t.Fatalf("unexpected commands or events: %v %v", f.commands, f.host.events)
	}
}

func TestUnassignedRevisionExpiresWhenServerChanges(t *testing.T) {
	f := demo(t)
	before := f.store.snapshot("one")["one"]
	other, err := openMappings(f.dir, "https://other.example")
	if err != nil {
		t.Fatal(err)
	}
	after := other.snapshot("one")["one"]
	if _, problem := other.save("one", before.Revision, "switch.a"); problem != "changed" {
		t.Fatalf("accepted stale save from another server: %q", problem)
	}
	if _, problem := other.save("one", after.Revision, "switch.a"); problem != "" {
		t.Fatal(problem)
	}
}

func TestPowerOnlyForVisibleMappings(t *testing.T) {
	f := demo(t)
	f.seed(t, "private", "switch.private")
	f.seed(t, "old", "switch.b")
	a := f.seed(t, "one", "switch.a")
	out := f.request(t, "GET", "/power", "", 200)
	var states map[string]status
	if json.Unmarshal([]byte(out), &states) != nil || len(states) != 1 || states["one"].Revision != a.Revision || strings.Contains(out, "switch.") || len(f.reads) != 1 || f.reads[0] != "states/switch.a" {
		t.Fatal(out, f.reads)
	}
	old := f.store.snapshot()["old"]
	data := f.request(t, "GET", "/switches", "", 200)
	if !strings.Contains(data, `"retired":true`) || strings.Contains(data, "private") {
		t.Fatal(data)
	}
	f.assign(t, "old", "", old.Revision, 200)
	f.assign(t, "two", "switch.b", f.store.snapshot("two")["two"].Revision, 200)
}

func TestAccessAndInputsFailClosed(t *testing.T) {
	f := demo(t)
	a := f.seed(t, "one", "switch.a")
	f.host.admin = false
	f.host.operate = false
	f.request(t, "GET", "/switches", "", 403)
	f.assign(t, "one", "", a.Revision, 403)
	f.changePower(t, a.Revision, "off", 403)
	f.host.denied = true
	f.changePower(t, a.Revision, "off", 503)
	w := httptest.NewRecorder()
	f.routes().ServeHTTP(w, httptest.NewRequest("GET", "/power", nil))
	if w.Code != 403 {
		t.Fatal("anonymous read accepted")
	}
	for _, body := range []string{`{}`, `{"target":"toggle","revision":"a"}`, `{"target":"off","revision":"a","entity":"switch.b"}`, `{"target":"on","revision":"a"}{}`} {
		f.request(t, "POST", "/power/one", body, 400)
	}
	if len(f.reads)+len(f.commands) != 0 {
		t.Fatal("denied access reached HA")
	}
}

func TestOffGuardAtCommandTime(t *testing.T) {
	f := demo(t)
	a := f.seed(t, "one", "switch.a")
	f.request(t, "GET", "/power", "", 200)
	printer := &f.host.fleet[0]
	for _, state := range []string{"PRINTING", "PAUSED", "BUSY", "ATTENTION", "ERROR", "UNKNOWN", ""} {
		printer.State["/state"] = json.RawMessage(fmt.Sprintf("%q", state))
		f.changePower(t, a.Revision, "off", 409)
	}
	printer.State["/state"] = json.RawMessage(`"FINISHED"`)
	for _, temp := range []string{"50.1", "245", "null", `"25"`} {
		printer.State["/tools/4/nozzle_temp"] = json.RawMessage(temp)
		f.changePower(t, a.Revision, "off", 409)
	}
	delete(printer.State, "/tools/4/nozzle_temp")
	delete(printer.State, "/tools/0/nozzle_temp")
	f.changePower(t, a.Revision, "off", 409)
	printer.State["/tools/0/nozzle_temp"] = json.RawMessage("50")
	printer.Dialog = &deviceapi.Dialog{}
	f.changePower(t, a.Revision, "off", 409)
	printer.Dialog = nil
	printer.Connected = false
	f.changePower(t, a.Revision, "off", 409)
	if len(f.commands) != 0 {
		t.Fatal("unsafe power-off", f.commands)
	}
	f.state = "off"
	f.changePower(t, a.Revision, "on", 200)
	if len(f.commands) != 1 || f.commands[0] != `POST services/switch/turn_on {"entity_id":"switch.a"}` {
		t.Fatal(f.commands)
	}
}

func TestOpenJobOverridesIdleTelemetry(t *testing.T) {
	f := demo(t)
	a := f.seed(t, "one", "switch.a")
	for _, state := range []string{"PRINTING", "PAUSED"} {
		f.host.current = &deviceapi.Job{State: state}
		if got := f.request(t, "GET", "/power", "", 200); !strings.Contains(got, `"blocked":"open_job"`) {
			t.Fatalf("open %s job left switch enabled: %s", state, got)
		}
		f.changePower(t, a.Revision, "off", 409)
	}
	f.host.current = nil
	f.host.jobsErr = errors.New("job store offline")
	if got := f.request(t, "GET", "/power", "", 200); !strings.Contains(got, `"blocked":"job"`) {
		t.Fatal(got)
	}
	f.changePower(t, a.Revision, "off", 409)
	if len(f.commands) != 0 {
		t.Fatal("sent power-off despite an open or unknown job")
	}
	f.state = "off"
	f.host.fleet[0].Connected = false
	f.changePower(t, a.Revision, "on", 200)
	if len(f.commands) != 1 {
		t.Fatal("power-on should not require the job store")
	}
}

func TestConfirmReportedStateWithoutResending(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := demo(t)
		a := f.seed(t, "one", "switch.a")
		f.delay = 3
		f.changePower(t, a.Revision, "off", 200)
		f.changePower(t, a.Revision, "off", 200)
		if len(f.commands) != 1 || f.commands[0] != `POST services/switch/turn_off {"entity_id":"switch.a"}` {
			t.Fatal(f.commands)
		}
		f.delay = 100
		if !strings.Contains(f.changePower(t, a.Revision, "off", 502), "unconfirmed") || len(f.commands) != 2 {
			t.Fatal("unconfirmed request was retried or reported as success")
		}
		f.delay = 0
		f.state = "unknown"
		f.changePower(t, a.Revision, "on", 502)
		if len(f.commands) != 2 {
			t.Fatal("unknown switch was actuated")
		}
	})
}

func TestRelayCanBeTemporarilyUnavailableAfterSwitching(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := demo(t)
		a := f.seed(t, "one", "switch.a")
		base := f.ha.client.Transport
		confirmations := 0
		f.ha.client.Transport = transport(func(r *http.Request) *http.Response {
			if r.Method == "GET" && len(f.commands) > 0 {
				confirmations++
				if confirmations == 1 {
					return answer(200, `{"entity_id":"switch.a","state":"unavailable"}`)
				}
			}
			res, err := base.RoundTrip(r)
			if err != nil {
				t.Fatal(err)
			}
			return res
		})
		f.changePower(t, a.Revision, "off", 200)
		if len(f.commands) != 1 || confirmations != 2 {
			t.Fatalf("commands: %v, confirmation reads: %d", f.commands, confirmations)
		}
	})
}

func TestAssignmentClaimsAndWriteFailure(t *testing.T) {
	f := demo(t)
	a := f.seed(t, "one", "switch.a")
	if _, ok := f.store.claim("one", a.Revision); !ok {
		t.Fatal("claim refused")
	}
	f.assign(t, "one", "switch.b", a.Revision, 409)
	f.changePower(t, a.Revision, "off", 409)
	f.store.release("one")
	f.store.file = f.dir
	f.assign(t, "one", "", a.Revision, 409)
	if f.store.snapshot()["one"] != a {
		t.Fatal("failed write discarded a mapping")
	}
}

func TestRedirectAndCredentialProtection(t *testing.T) {
	for _, address := range []string{"ftp://test", "http://user:pass@host/", "https://host:2345", "https://host?secret=value", "http://host/#frag"} {
		if h := newAssistant(options{URL: address, Token: "test"}); h.problem != "address" {
			t.Error(address)
		}
	}
	f := demo(t)
	attempts := 0
	f.ha.client.Transport = transport(func(r *http.Request) *http.Response {
		attempts++
		res := answer(302, "private-token")
		res.Header.Set("Location", "https://other.example/api/states")
		return res
	})
	if !strings.Contains(f.request(t, "GET", "/switches", "", 200), "unreachable") || attempts != 1 {
		t.Fatal("followed redirect")
	}
	f.ha.client.Transport = transport(func(*http.Request) *http.Response { return answer(401, "private-token") })
	if !strings.Contains(f.request(t, "GET", "/switches", "", 200), "credentials") {
		t.Fatal("missing token warning")
	}
}
