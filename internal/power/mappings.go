package power

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"sync"
)

// A browser can request power only for the exact assignment it saw.
// Remapping, including removing and adding the same switch, invalidates it.
type assignment struct {
	Entity   string `json:"entity"`
	Revision string `json:"revision"`
}

type mappings struct {
	mu         sync.Mutex
	file, base string
	entries    map[string]assignment
	empty      map[string]string
	busy       map[string]bool
}

type saved struct {
	URL     string                `json:"url"`
	Entries map[string]assignment `json:"mappings"`
}

func openMappings(dir, base string) (*mappings, error) {
	m := &mappings{
		file: filepath.Join(dir, "switches.json"), base: base,
		entries: make(map[string]assignment),
		empty:   make(map[string]string),
		busy:    make(map[string]bool),
	}
	data, err := os.ReadFile(m.file)
	if errors.Is(err, os.ErrNotExist) {
		return m, nil
	}
	if err != nil {
		return nil, err
	}
	var doc saved
	if err := json.Unmarshal(data, &doc); err != nil || doc.Entries == nil {
		return nil, errors.New("invalid switch mapping file")
	}
	// Never carry an outlet assignment over to a different HA instance.
	if doc.URL != base {
		return m, nil
	}
	seen := map[string]bool{}
	for id, a := range doc.Entries {
		if id == "" || a.Revision == "" || !switchID.MatchString(a.Entity) || seen[a.Entity] {
			return nil, errors.New("invalid switch assignment")
		}
		seen[a.Entity] = true
	}
	m.entries = doc.Entries
	return m, nil
}

// Only the settings view needs rows without a switch. Give each such row a
// revision so a delayed save cannot undo a later clear. These revisions
// expire on restart, including when the Home Assistant address changes.
func (m *mappings) snapshot(includeEmpty ...string) map[string]assignment {
	m.mu.Lock()
	defer m.mu.Unlock()
	rows := maps.Clone(m.entries)
	for _, id := range includeEmpty {
		if _, ok := rows[id]; ok {
			continue
		}
		if m.empty[id] == "" {
			m.empty[id] = rand.Text()
		}
		rows[id] = assignment{Revision: m.empty[id]}
	}
	return rows
}

func (m *mappings) save(id, revision, entity string) (assignment, string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	current, assigned := m.entries[id]
	if !assigned {
		current.Revision = m.empty[id]
	}
	if revision == "" || m.busy[id] || current.Revision != revision {
		return assignment{}, "changed"
	}
	if current.Entity == entity {
		return current, ""
	}
	next := maps.Clone(m.entries)
	delete(next, id)
	result := assignment{Entity: entity, Revision: rand.Text()}
	if entity != "" {
		if !switchID.MatchString(entity) {
			return assignment{}, "invalid"
		}
		for _, other := range next {
			if other.Entity == entity {
				return assignment{}, "assigned"
			}
		}
		next[id] = result
	}
	if err := m.write(next); err != nil {
		return assignment{}, "storage"
	}
	m.entries = next
	if entity == "" {
		m.empty[id] = result.Revision
	} else {
		delete(m.empty, id)
	}
	return result, ""
}

func (m *mappings) write(next map[string]assignment) error {
	f, err := os.CreateTemp(filepath.Dir(m.file), ".switches-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(saved{URL: m.base, Entries: next})
	closed := f.Close()
	if err != nil {
		return err
	}
	if closed != nil {
		return closed
	}
	return os.Rename(f.Name(), m.file)
}

// Keep an assignment stable across the Home Assistant call, without
// holding a mutex during network I/O or blocking other printers.
func (m *mappings) claim(id, revision string) (string, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, ok := m.entries[id]
	if !ok || a.Revision != revision || m.busy[id] {
		return "", false
	}
	m.busy[id] = true
	return a.Entity, true
}

func (m *mappings) release(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.busy, id)
}
