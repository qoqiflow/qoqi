package flowrt

import (
	"crypto/sha256"
	"encoding/json"
	"sync"
	"time"
)

// measured is what the instances of a runtime traced with trace.measure,
// as far as a total goes: std.trace.total, what a budget of a model is
// checked against. A sample counts once, however many times the step
// that traced it runs: it is known by its instance, its name, its unit
// and the key it was given, as the console knows it.
type measured struct {
	mu      sync.Mutex
	seen    map[string]bool
	samples []sample
}

type sample struct {
	id     string
	name   string
	amount float64
	at     int64
}

// keptFor is how long a sample is kept: the longest a total is counted
// over is 30 days.
const keptFor = 31 * 24 * time.Hour

func (m *measured) note(inst *Instance, line string) {
	var record struct {
		Kind, Name string
		Time       string
		Data       struct {
			Value *float64
			Unit  string
			Key   string
		}
	}
	if json.Unmarshal([]byte(line), &record) != nil || record.Kind != "measure" || record.Data.Value == nil {
		return
	}
	identity, _ := json.Marshal([]string{inst.ID, inst.Birth, record.Name, record.Data.Unit, record.Data.Key})
	sum := sha256.Sum256(identity)
	id := string(sum[:])
	now := time.Now()
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.seen == nil {
		m.seen = map[string]bool{}
	}
	if m.seen[id] {
		return
	}
	// Those too old to count are dropped as new ones come
	cut := now.Add(-keptFor).UnixMilli()
	kept := m.samples[:0]
	for _, s := range m.samples {
		if s.at >= cut {
			kept = append(kept, s)
		} else {
			delete(m.seen, s.id)
		}
	}
	m.samples = append(kept, sample{id: id, name: record.Name, amount: *record.Data.Value, at: now.UnixMilli()})
	m.seen[id] = true
}

func (m *measured) total(name string, since int64) float64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	sum := 0.0
	for _, s := range m.samples {
		if s.name == name && s.at >= since {
			sum += s.amount
		}
	}
	return sum
}

// total is what the program traced of a measure since a time: the larger
// of what the observer kept, which outlives the runtime but may lag a
// little, and what the runtime saw itself.
func (r *Runtime) total(name string, since int64) float64 {
	sum := r.measured.total(name, since)
	if r.Totals != nil {
		if kept, err := r.Totals(r.Name, name, since); err == nil && kept > sum {
			sum = kept
		}
	}
	return sum
}
