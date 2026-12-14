package flowd

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/qoqiflow/qoqi/internal/flowrt"
)

// What happens, as it happens: GET /api/events is a stream of server-sent
// events, one JSON object each, that the pages read to stay current
// without asking again and again.
//
//	{"kind": "instance", "instance": {...}}           started, woken, asleep, stopped, ended
//	{"kind": "step", "id": "order:1", "step": "book", "key": "order:1/fecc/0:0:book#1"}
//	{"kind": "output", "id": "order:1", "text": "[vans] van-3 takes hold-1 to Lyon"}
//	{"kind": "deploy", "text": "shop"}                  a version of a program deployed
//
// The program's output is kept too, the last lines of it, each with the
// instance that printed it: GET /api/output.

// Event is one thing that happened.
type Event struct {
	Kind     string `json:"kind"`
	At       string `json:"at"`
	ID       string `json:"id,omitempty"`
	Session  string `json:"session,omitempty"` // ordinary program, outside a flow
	Instance *View  `json:"instance,omitempty"`
	Step     string `json:"step,omitempty"`
	Key      string `json:"key,omitempty"`
	Once     bool   `json:"once,omitempty"`
	Text     string `json:"text,omitempty"`
}

// Line is a line the program printed.
type Line struct {
	At   string `json:"at"`
	ID   string `json:"id,omitempty"` // the instance being run when it was printed
	Text string `json:"text"`
}

const keptLines = 2000

type hub struct {
	recording bool
	pending   []observation
	births    map[string]string
	mu        sync.Mutex
	clients   map[chan Event]bool
	seen      map[string]string // by instance, what it looked like last
	flowOf    map[string]string // by instance, its flow
	programOf map[string]string // by instance, the program it is of
	looked    map[string]bool   // the programs looked at once: what is new in them was started since
	lines     []Line
	partial   map[string][]byte // by instance, a line printed without its end yet
}

func newHub() *hub {
	return &hub{births: map[string]string{}, clients: map[chan Event]bool{}, seen: map[string]string{}, flowOf: map[string]string{}, programOf: map[string]string{}, looked: map[string]bool{}, partial: map[string][]byte{}}
}

func stamp() string { return time.Now().UTC().Format(time.RFC3339Nano) }

func (h *hub) send(e Event) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.sendLocked(observation{Event: e})
}

// Publish once. The live stream and the durable batch see the same event,
// including the identity in effect when the event was produced.
func (h *hub) sendLocked(o observation) {
	e := o.Event
	if h.recording && e.ID != "" {
		o.birth, o.flow = h.births[e.ID], h.flowOf[e.ID]
		if o.program == "" {
			o.program = h.programOf[e.ID]
		}
		h.pending = append(h.pending, o)
	}
	for c := range h.clients {
		select {
		case c <- e:
		default:
			// Reconnecting reloads the current state. Staying connected
			// after a gap could leave the last transition invisible.
			delete(h.clients, c)
			close(c)
		}
	}
}

func (h *hub) subscribe() chan Event {
	c := make(chan Event, 256)
	h.mu.Lock()
	h.clients[c] = true
	h.mu.Unlock()
	return c
}

func (h *hub) unsubscribe(c chan Event) {
	h.mu.Lock()
	delete(h.clients, c)
	h.mu.Unlock()
}

// writer is where an instance prints: what it prints is kept line by
// line, with its name. Instances run side by side, each with its own.
func (h *hub) writer(id string) io.Writer { return printer{h, id} }

type printer struct {
	h  *hub
	id string
}

func (p printer) Write(b []byte) (int, error) {
	h := p.h
	h.mu.Lock()
	defer h.mu.Unlock()
	partial := append(h.partial[p.id], b...)
	for {
		i := bytes.IndexByte(partial, '\n')
		if i < 0 {
			break
		}
		h.line(p.id, string(partial[:i]))
		partial = partial[i+1:]
	}
	if len(partial) > 0 {
		h.partial[p.id] = partial
	} else {
		delete(h.partial, p.id)
	}
	return len(b), nil
}

// flush keeps a line an instance printed without its end, once it is no
// longer running: it is done printing, for now.
func (h *hub) flush(id string) {
	if partial, ok := h.partial[id]; ok {
		h.line(id, string(partial))
		delete(h.partial, id)
	}
}

func (h *hub) line(id, text string) {
	l := Line{At: stamp(), ID: id, Text: strings.TrimRight(text, "\r")}
	h.lines = append(h.lines, l)
	if len(h.lines) > keptLines {
		h.lines = append([]Line(nil), h.lines[len(h.lines)-keptLines:]...)
	}
	h.sendLocked(observation{Event: Event{Kind: "output", At: l.At, ID: l.ID, Text: l.Text}})
}

func (h *hub) output(id string, limit int) []Line {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := []Line{}
	for _, l := range h.lines {
		if id == "" || l.ID == id {
			out = append(out, l)
		}
	}
	if limit > 0 && len(out) > limit {
		out = out[len(out)-limit:]
	}
	return out
}

// observe sends an event for every instance given that changed since it
// was last looked at. Given those
// written lately, or all of them (see Daemon.look).
func (h *hub) observe(instances []*flowrt.Instance, program string, held bool, decorate ...func(*flowrt.Instance, *View)) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, inst := range instances {
		h.births[inst.ID] = inst.Birth
		if inst.Status != flowrt.Running {
			h.flush(inst.ID)
		}
		h.flowOf[inst.ID] = inst.Flow
		h.programOf[inst.ID] = program
		v := viewOf(inst)
		for _, fn := range decorate {
			fn(inst, &v)
		}
		retries := 0
		for _, n := range inst.Tries {
			if n > 1 {
				retries += n - 1
			}
		}
		signature := fmt.Sprint(program, v.Birth, v.Version, v.Aside, v.Behind, v.Stage, v.Pass, v.Status, v.WakeAt, v.Phase, v.Cancel, v.Stopped, v.Steps, retries, len(inst.Tries), v.Replaying, len(v.Undos), len(v.Children), v.Awaits, len(inst.State))
		if h.seen[inst.ID] == signature {
			continue
		}
		h.seen[inst.ID] = signature
		event := Event{Kind: "instance", At: stamp(), ID: inst.ID, Instance: &v}
		h.sendLocked(observation{Event: event, program: program, retries: retries,
			steps: len(inst.Tries), initial: !h.looked[program], held: held})
	}
	h.looked[program] = true
}

// events streams what happens, until the client goes.
func (d *Daemon) events(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		fail(w, http.StatusInternalServerError, "stream", "this connection cannot stream")
		return
	}
	var changes <-chan struct{}
	var id string
	if principalOf(r).User != "" {
		cookie, err := r.Cookie(sessionCookie)
		if err != nil {
			return
		}
		id = sessionID(cookie.Value)
		changes = d.Keep.changes()
		if _, ok := d.Keep.Session(id, time.Now().UnixMilli()); !ok {
			fail(w, http.StatusUnauthorized, "session", "sign in again")
			return
		}
	}
	valid := func() bool {
		if id == "" {
			return true
		}
		changes = d.Keep.changes()
		s, ok := d.Keep.Session(id, time.Now().UnixMilli())
		return ok && !s.Renew
	}
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	compact := r.URL.Query().Get("compact") == "1"
	c := d.hub.subscribe()
	defer d.hub.unsubscribe(c)
	fmt.Fprint(w, ": the events of the daemon\n\n")
	flusher.Flush()
	alive := time.NewTicker(15 * time.Second)
	defer alive.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-changes:
			if !valid() {
				return
			}
			continue
		case <-alive.C:
			if !valid() {
				return
			}
			fmt.Fprint(w, ": still here\n\n")
		case e, ok := <-c:
			if !ok {
				return
			}
			select {
			case <-changes:
				if !valid() {
					return
				}
			default:
			}
			if compact {
				// The paged console needs invalidation keys only.
				e = Event{ID: e.ID, Kind: e.Kind, At: e.At}
			}
			data, _ := json.Marshal(e)
			fmt.Fprintf(w, "data: %s\n\n", data)
		}
		flusher.Flush()
	}
}

func (h *hub) identify(inst *flowrt.Instance, program string) {
	h.mu.Lock()
	h.births[inst.ID] = inst.Birth
	h.flowOf[inst.ID] = inst.Flow
	h.programOf[inst.ID] = program
	h.mu.Unlock()
}
