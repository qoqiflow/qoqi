package flowrt

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
)

// Hook is the address an inbox of an instance is called at from
// outside, without the daemon's token: a provider that answers later is
// given it, and calls back there. Its token is the secret, drawn at
// random, and the store keeps it with the inbox it leads to.
type Hook struct {
	Token    string
	Instance string
	Inbox    string
	Calls    int   // how many calls it takes in all, 0 for any number
	Ends     int64 // when it stops taking them, in milliseconds; 0 for never
	Came     int   // how many it has taken
}

// What a call to a hook is refused with, besides ErrEnded and ErrFull.
var (
	ErrNoHook = errors.New("no inbox has this address")
	ErrClosed = errors.New("this address takes no more calls")
	// ErrNotData is a message that is not JSON
	ErrNotData = errors.New("a message is data, as JSON")
)

// HookPath is where a hook is called on the daemon, before its token.
const HookPath = "/hooks/"

// HookURL is the address of a token, as the world calls it.
func (r *Runtime) HookURL(token string) string {
	return strings.TrimRight(r.HookBase, "/") + HookPath + token
}

// newToken draws the token of a hook: 32 bytes at random, as text that
// fits in a URL.
func (r *Runtime) newToken(instance, inbox string) string {
	if r.NewToken != nil {
		return r.NewToken(instance, inbox)
	}
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// Hook gives the address of an inbox of the instance, making it the
// first time with the calls it takes and how long, in milliseconds (0
// for any number, and for as long as the instance lives). An inbox has
// one address: asked again, it gives the same, as it was first made.
func (h *host) Hook(inbox string, calls int, lasts int64) (string, error) {
	if _, err := inboxField(h.inst, inbox); err != nil {
		return "", err
	}
	if calls < 0 || lasts < 0 {
		return "", fmt.Errorf("an address takes a number of calls, and lasts a while, neither below 0")
	}
	hook := Hook{Token: h.r.newToken(h.inst.ID, inbox), Instance: h.inst.ID, Inbox: inbox, Calls: calls}
	if lasts > 0 {
		hook.Ends = h.r.Now() + lasts
	}
	kept, err := h.r.Store.Hook(hook)
	if err != nil {
		return "", fmt.Errorf("the address of the inbox %s could not be kept: %v", inbox, err)
	}
	return h.r.HookURL(kept.Token), nil
}

// HookOf gives the hook of a token, the flow of its instance, and
// whether its inbox takes the request as it came, an Inbox<Request>,
// rather than its body.
func (r *Runtime) HookOf(token string) (hook Hook, flow string, raw bool, err error) {
	r.swap.RLock()
	defer r.swap.RUnlock()

	hook, ok, err := r.Store.HookOf(token)
	if err != nil {
		return Hook{}, "", false, err
	}
	if !ok {
		return Hook{}, "", false, ErrNoHook
	}
	inst, ok, err := r.Store.Get(hook.Instance)
	if err != nil {
		return Hook{}, "", false, err
	}
	if !ok {
		return Hook{}, "", false, ErrNoHook
	}
	return hook, inst.Flow, r.messageType(inst, hook.Inbox) == RequestType, nil
}

// RequestType is the struct of std.flow an inbox takes a request as it
// came by.
const RequestType = "std.flow.Request"

// RequestMessage is a request that came to an address, as an
// Inbox<Request> takes it: a std.flow.Request, its headers and its query
// each a Dict of std.dict, their keys in alphabetical order.
func RequestMessage(headers, query map[string]string, body string) []byte {
	data, _ := json.Marshal(map[string]any{
		"$type":   RequestType,
		"headers": dictOf(headers),
		"query":   dictOf(query),
		"body":    body,
	})
	return data
}

// dictOf is a Dict of texts, as the program holds one: its keys and its
// values side by side, with no index while it has none.
func dictOf(texts map[string]string) map[string]any {
	keys := make([]string, 0, len(texts))
	for key := range texts {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	values := make([]string, len(keys))
	for i, key := range keys {
		values[i] = texts[key]
	}
	return map[string]any{"$type": "std.dict.Dict", "keys": keys, "values": values, "count": len(keys), "index": nil, "dead": nil, "removed": 0}
}

// Hooks are the addresses the inboxes of an instance gave, by inbox.
func (r *Runtime) Hooks(id string) map[string]string {
	hooks := r.Store.Hooks(id)
	if len(hooks) == 0 {
		return nil
	}
	out := map[string]string{}
	for _, hook := range hooks {
		out[hook.Inbox] = r.HookURL(hook.Token)
	}
	return out
}

// Call gives an instance a message that came to the address of one of
// its inboxes, as Send does from inside: a key that came before is
// already there. A token no inbox has is ErrNoHook; an address past its
// calls or its time, ErrClosed.
func (r *Runtime) Call(token, key string, message []byte) (already bool, err error) {
	r.swap.RLock()
	defer r.swap.RUnlock()

	hook, ok, err := r.Store.HookOf(token)
	if err != nil {
		return false, err
	}
	if !ok {
		return false, ErrNoHook
	}
	inst, ok, err := r.Store.Get(hook.Instance)
	if err != nil {
		return false, err
	}
	if !ok {
		return false, ErrNoHook
	}
	capacity, message, err := r.forInbox(inst, hook.Inbox, message)
	if err != nil {
		return false, err
	}
	return r.Store.Call(token, key, message, capacity, r.Now())
}

// CallStatus is what the daemon answers a call to a hook with: 202 when
// it is kept, or was before; 404 for an address no inbox has, or the
// inbox of an instance that has ended; 410 for one that takes no more
// calls; 429 for an inbox that is full, to be called again later; 400
// for a message that is not JSON.
func CallStatus(err error) int {
	switch {
	case err == nil:
		return http.StatusAccepted
	case errors.Is(err, ErrNoHook), errors.Is(err, ErrEnded):
		return http.StatusNotFound
	case errors.Is(err, ErrClosed):
		return http.StatusGone
	case errors.Is(err, ErrFull):
		return http.StatusTooManyRequests
	case errors.Is(err, ErrNotData):
		return http.StatusBadRequest
	}
	return http.StatusInternalServerError
}

// inboxField is an inbox of an instance, as its fields hold it.
func inboxField(inst *Instance, inbox string) (capacity int, err error) {
	var fields map[string]json.RawMessage
	_ = json.Unmarshal(inst.Fields, &fields)
	var field struct {
		Type     string `json:"$type"`
		Capacity int    `json:"capacity"`
	}
	if err := json.Unmarshal(fields[inbox], &field); err != nil || field.Type != "std.flow.Inbox" {
		return 0, fmt.Errorf("%s, an instance of %s, has no inbox %s", inst.ID, inst.Flow, inbox)
	}
	return field.Capacity, nil
}

// messageType is the struct the messages of an inbox are, "" for
// another type.
func (r *Runtime) messageType(inst *Instance, inbox string) string {
	chunk, err := r.chunkOf(inst)
	if err != nil {
		return ""
	}
	if idx := chunk.FindPrototype(inst.Flow + ".run"); idx >= 0 {
		for _, box := range chunk.Prototypes[idx].Inboxes {
			if box.Name == inbox {
				return box.Message
			}
		}
	}
	return ""
}

// forInbox is how many messages an inbox holds, and a message for it:
// data, a struct written without its type of the inbox's.
func (r *Runtime) forInbox(inst *Instance, inbox string, message []byte) (int, []byte, error) {
	capacity, err := inboxField(inst, inbox)
	if err != nil {
		return 0, nil, err
	}
	if !json.Valid(message) {
		return 0, nil, ErrNotData
	}
	if t := r.messageType(inst, inbox); t != "" {
		message = typedAs(message, t)
	}
	return capacity, message, nil
}
