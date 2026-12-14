package flowd

import (
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/qoqiflow/qoqi/internal/flowrt"
)

// hookLimit is the largest body a call to the address of an inbox may
// have, when the daemon does not say.
const hookLimit = 1 << 20

// hook takes a call to the address an inbox gave with url: POST
// /hooks/{token}, without the daemon's token, the token of the address
// being the secret. The body is the message, as JSON, or, for an
// Inbox<Request>, the request is, as it came. It answers at once: 202
// once the message is kept, before the instance runs; 404 for a token no
// inbox has, or an instance that has ended; 410 for an address that takes
// no more calls; 413 for a body past the limit; 429 for an inbox that is
// full. A call sent twice with the same Idempotency-Key, or Webhook-Id,
// is one message.
func (d *Daemon) hook(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		fail(w, http.StatusMethodNotAllowed, "method", "an address is called with POST")
		return
	}
	token := strings.TrimPrefix(r.URL.Path, flowrt.HookPath)
	limit := d.HookLimit
	if limit <= 0 {
		limit = hookLimit
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			fail(w, http.StatusRequestEntityTooLarge, "tooLarge", "the body of a call is at most "+sizeOf(limit))
			return
		}
		fail(w, http.StatusBadRequest, "request", "the body could not be read: "+err.Error())
		return
	}
	key := r.Header.Get("Idempotency-Key")
	if key == "" {
		key = r.Header.Get("Webhook-Id")
	}

	d.deploying.RLock()
	defer d.deploying.RUnlock()
	for _, p := range d.programs() {
		if token == "" || strings.Contains(token, "/") {
			break
		}
		hook, flow, raw, err := p.Runtime.HookOf(token)
		if errors.Is(err, flowrt.ErrNoHook) {
			continue
		}
		if err != nil {
			fail(w, http.StatusInternalServerError, "store", err.Error())
			return
		}
		message := body
		if raw {
			message = flowrt.RequestMessage(headersOf(r), queryOf(r), string(body))
		} else {
			inst, ok, err := p.Runtime.Store.Get(hook.Instance)
			if err != nil || !ok {
				fail(w, http.StatusServiceUnavailable, "store", "cannot read the instance of the inbox")
				return
			}
			schema, err := d.schemaAt(p.Runtime, inst.Version)
			if err != nil {
				fail(w, http.StatusServiceUnavailable, "schema", err.Error())
				return
			}
			if schema != nil {
				if message, err = schema.ConformMessage(flow, hook.Inbox, body); err != nil {
					fail(w, http.StatusBadRequest, "message", err.Error())
					return
				}
			}
		}
		already, err := p.Runtime.Call(token, key, message)
		switch status := flowrt.CallStatus(err); {
		case err == nil && already:
			answer(w, http.StatusAccepted, map[string]string{"received": "already"})
		case err == nil:
			d.note(hook.Instance, "message", hook.Inbox, "")
			d.poke()
			answer(w, http.StatusAccepted, map[string]string{"received": "delivered"})
		case errors.Is(err, flowrt.ErrEnded):
			fail(w, status, "notFound", "no inbox has this address")
		case errors.Is(err, flowrt.ErrClosed):
			fail(w, status, "closed", err.Error())
		case errors.Is(err, flowrt.ErrFull):
			w.Header().Set("Retry-After", "5")
			fail(w, status, "full", "the inbox is full: call again later")
		case errors.Is(err, flowrt.ErrNotData):
			fail(w, status, "message", "the body is the message, as JSON")
		default:
			fail(w, status, "call", err.Error())
		}
		return
	}
	// The address of an instance set aside: the provider calls again
	// once its program is deployed again
	for _, held := range d.helds() {
		if token == "" || strings.Contains(token, "/") {
			break
		}
		if _, ok, err := held.Store.HookOf(token); err == nil && ok {
			w.Header().Set("Retry-After", "60")
			fail(w, http.StatusServiceUnavailable, "aside", "the instance of this address is set aside: "+held.Why)
			return
		}
	}
	fail(w, http.StatusNotFound, "notFound", "no inbox has this address")
}

// headersOf are the headers of a request, their names in lower case;
// one given twice has its values joined by commas, as HTTP reads them.
func headersOf(r *http.Request) map[string]string {
	out := map[string]string{}
	for name, values := range r.Header {
		out[strings.ToLower(name)] = strings.Join(values, ", ")
	}
	return out
}

// queryOf is the query of a request: a name given twice keeps its first
// value.
func queryOf(r *http.Request) map[string]string {
	out := map[string]string{}
	for name, values := range r.URL.Query() {
		if len(values) > 0 {
			out[name] = values[0]
		}
	}
	return out
}

// sizeOf is a number of bytes as a person reads it: 1 MB, 512 KB.
func sizeOf(n int64) string {
	switch {
	case n >= 1<<20 && n%(1<<20) == 0:
		return strconv.FormatInt(n>>20, 10) + " MB"
	case n >= 1<<10 && n%(1<<10) == 0:
		return strconv.FormatInt(n>>10, 10) + " KB"
	}
	return strconv.FormatInt(n, 10) + " bytes"
}
