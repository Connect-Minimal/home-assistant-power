package power

import (
	"cmp"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/prusa3d/prusa-connect/sdk/accessapi"
	"github.com/prusa3d/prusa-connect/sdk/deviceapi"
	"github.com/prusa3d/prusa-connect/sdk/routesapi"
)

type fleet interface {
	List(context.Context, deviceapi.ListParams) (deviceapi.Page, error)
	Get(context.Context, deviceapi.GetParams) (deviceapi.Device, error)
	Jobs(context.Context, deviceapi.JobsParams) (deviceapi.Jobs, error)
}

type service struct {
	devices fleet
	access  accessapi.Access
	ha      *assistant
	store   *mappings
	notify  func(context.Context, string)
}

func (s *service) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /switches", s.settings)
	mux.HandleFunc("PUT /mappings/{id}", s.assign)
	mux.HandleFunc("GET /power", s.read)
	mux.HandleFunc("POST /power/{id}", s.change)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		// Stay inside the host's ten-second call budget.
		ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
		defer cancel()
		if routesapi.PrincipalOf(r) == "" {
			reject(w, 403, "denied")
			return
		}
		if s.store == nil {
			reject(w, 503, "setup")
			return
		}
		mux.ServeHTTP(w, r.WithContext(ctx))
	})
}

func respond(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(body)
}

func reject(w http.ResponseWriter, status int, code string) {
	respond(w, status, map[string]any{"status": status, "title": http.StatusText(status), "code": code})
}

func valid(w http.ResponseWriter, r *http.Request, v any) bool {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	d.DisallowUnknownFields()
	return d.Decode(v) == nil && d.Decode(new(any)) == io.EOF
}

func (s *service) allowed(w http.ResponseWriter, r *http.Request, action, kind, id string) bool {
	d, err := s.access.Check(r.Context(), accessapi.CheckParams{
		Subject: routesapi.PrincipalOf(r), Action: action, ObjectType: kind, ObjectID: id,
	})
	if err != nil {
		reject(w, 503, "access")
		return false
	}
	if !d.Allowed {
		reject(w, 403, "denied")
		return false
	}
	return true
}

// The device API filters every page by the requesting user's visibility.
func (s *service) printers(r *http.Request) ([]deviceapi.Device, error) {
	params := deviceapi.ListParams{Principal: routesapi.PrincipalOf(r), Limit: deviceapi.DefaultPageLimit}
	var list []deviceapi.Device
	for {
		page, err := s.devices.List(r.Context(), params)
		if err != nil {
			return nil, err
		}
		for _, d := range page.Items {
			if d.Kind == "printer" && !d.Retired {
				list = append(list, d)
			}
		}
		params.Offset += len(page.Items)
		if len(page.Items) == 0 || params.Offset >= page.Total {
			return list, nil
		}
	}
}

func (s *service) printer(r *http.Request, id string) (deviceapi.Device, bool) {
	d, err := s.devices.Get(r.Context(), deviceapi.GetParams{ID: id, Principal: routesapi.PrincipalOf(r)})
	return d, err == nil && d.ID == id && d.Kind == "printer"
}

type printerRow struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Model   string `json:"model,omitempty"`
	Retired bool   `json:"retired,omitempty"`
	assignment
}

func (s *service) settings(w http.ResponseWriter, r *http.Request) {
	if !s.allowed(w, r, "configure_resource", "resource_kind", "sink") {
		return
	}
	devices, err := s.printers(r)
	if err != nil {
		reject(w, 503, "fleet")
		return
	}
	ids := make([]string, len(devices))
	for i, d := range devices {
		ids[i] = d.ID
	}
	entries := s.store.snapshot(ids...)
	rows := make([]printerRow, 0, len(devices))
	for _, d := range devices {
		rows = append(rows, printerRow{ID: d.ID, Name: cmp.Or(d.Name, d.Serial, d.ID), Model: d.Model, assignment: entries[d.ID]})
		delete(entries, d.ID)
	}
	// A retired printer drops out of List. Let an administrator release
	// its switch, but never infer retirement from a visibility change.
	reserved := map[string]bool{}
	for id, a := range entries {
		if d, ok := s.printer(r, id); ok && d.Retired {
			rows = append(rows, printerRow{ID: id, Name: cmp.Or(d.Name, d.Serial, id), Retired: true, assignment: a})
		} else {
			reserved[a.Entity] = true
		}
	}
	switches, problem := s.ha.switches(r.Context())
	switches = slices.DeleteFunc(switches, func(item choice) bool { return reserved[item.ID] })
	respond(w, 200, map[string]any{"printers": rows, "switches": switches, "problem": problem})
}

func (s *service) assign(w http.ResponseWriter, r *http.Request) {
	if !s.allowed(w, r, "configure_resource", "resource_kind", "sink") {
		return
	}
	id := r.PathValue("id")
	var in struct {
		Entity   *string `json:"entity"`
		Revision *string `json:"revision"`
	}
	if !valid(w, r, &in) || in.Entity == nil || in.Revision == nil {
		reject(w, 400, "invalid")
		return
	}
	d, ok := s.printer(r, id)
	if !ok || d.Retired && *in.Entity != "" {
		reject(w, 404, "fleet")
		return
	}
	if *in.Entity != "" {
		// Unavailable is still a real switch. Arbitrary entities, missing
		// switches and network failures must not replace a working mapping.
		if _, problem := s.ha.state(r.Context(), *in.Entity); problem != "" && problem != "unavailable" {
			reject(w, 409, problem)
			return
		}
	}
	result, problem := s.store.save(id, *in.Revision, *in.Entity)
	if problem != "" {
		reject(w, 409, problem)
		return
	}
	s.notify(r.Context(), "mappings")
	respond(w, 200, result)
}

type status struct {
	Revision string `json:"revision"`
	State    string `json:"state"`
	Blocked  string `json:"blocked,omitempty"`
}

func (s *service) read(w http.ResponseWriter, r *http.Request) {
	entries := s.store.snapshot()
	out := map[string]status{}
	if len(entries) == 0 {
		respond(w, 200, out)
		return
	}
	devices, err := s.printers(r)
	if err != nil {
		reject(w, 503, "fleet")
		return
	}
	// The two slots share a single request. Bound the fan-out to Home
	// Assistant and never read unrelated entities on this route.
	var workers sync.WaitGroup
	var mu sync.Mutex
	slots := make(chan struct{}, 6)
	for _, d := range devices {
		a, ok := entries[d.ID]
		if !ok {
			continue
		}
		slots <- struct{}{}
		workers.Go(func() {
			defer func() { <-slots }()
			state, problem := s.ha.state(r.Context(), a.Entity)
			if state == "on" {
				problem = s.offBlock(r, d)
			}
			if state == "" {
				state = "unavailable"
			}
			mu.Lock()
			out[d.ID] = status{Revision: a.Revision, State: state, Blocked: problem}
			mu.Unlock()
		})
	}
	workers.Wait()
	respond(w, 200, out)
}

// Only a live, quiescent printer with usable temperature data can be
// switched off. Connected=false leaves stale readings in the device tree.
func (s *service) offBlock(r *http.Request, d deviceapi.Device) string {
	if !d.Connected {
		return "offline"
	}
	switch string(d.State["/state"]) {
	case `"IDLE"`, `"READY"`, `"FINISHED"`, `"STOPPED"`:
	default:
		return "busy"
	}
	if d.Dialog != nil {
		return "busy"
	}
	seen := false
	for path, raw := range d.State {
		if !strings.HasPrefix(path, "/tools/") || !strings.HasSuffix(path, "/nozzle_temp") {
			continue
		}
		var temp *float64
		if json.Unmarshal(raw, &temp) != nil || temp == nil {
			return "temperature"
		}
		if *temp > 50 {
			return "hot"
		}
		seen = true
	}
	if !seen {
		return "temperature"
	}
	// PCL keeps the current job separately from live telemetry. A reconnect
	// can leave the two out of sync until the next report.
	jobs, err := s.devices.Jobs(r.Context(), deviceapi.JobsParams{ID: d.ID, Principal: routesapi.PrincipalOf(r)})
	if err != nil {
		return "job"
	}
	if jobs.Current != nil {
		return "open_job"
	}
	return ""
}

func (s *service) change(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var in struct {
		Revision string `json:"revision"`
		Target   string `json:"target"`
	}
	if !valid(w, r, &in) || in.Revision == "" || (in.Target != "on" && in.Target != "off") {
		reject(w, 400, "invalid")
		return
	}
	if !s.allowed(w, r, "operate", "device", id) {
		return
	}
	entity, ok := s.store.claim(id, in.Revision)
	if !ok {
		reject(w, 409, "changed")
		return
	}
	defer s.store.release(id)
	current, problem := s.ha.state(r.Context(), entity)
	if problem != "" {
		reject(w, 502, problem)
		return
	}
	// Read again at the point of action, even if the card still says idle.
	d, ok := s.printer(r, id)
	if !ok || d.Retired {
		reject(w, 404, "fleet")
		return
	}
	if current != in.Target {
		if in.Target == "off" {
			if reason := s.offBlock(r, d); reason != "" {
				reject(w, 409, reason)
				return
			}
		}
		if problem := s.ha.set(r.Context(), entity, in.Target); problem != "" {
			reject(w, 502, problem)
			return
		}
		s.notify(r.Context(), "power")
	}
	respond(w, 200, status{Revision: in.Revision, State: in.Target})
}
