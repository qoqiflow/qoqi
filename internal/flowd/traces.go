package flowd

import (
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"regexp"
	"strings"
	"unicode/utf8"
)

const programBirth = "program:"

var programSession = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// programTrace accepts one record from std.trace.withConsole. A program
// can never select a flow, step key, event kind in the journal or receipt
// time. Its session lives in a separate namespace from flow births.
func (d *Daemon) programTrace(w http.ResponseWriter, r *http.Request) {
	if !principalOf(r).Token || d.Token == "" {
		fail(w, http.StatusForbidden, "token", "publishing program traces requires the daemon token")
		return
	}
	if d.Keep == nil || d.Keep.disableTrace {
		fail(w, http.StatusForbidden, "trace", "this daemon does not collect traces")
		return
	}
	session := r.PathValue("session")
	if !programSession.MatchString(session) {
		fail(w, http.StatusBadRequest, "session", "expected a session UUID")
		return
	}
	if content, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); content != "application/json" {
		fail(w, http.StatusUnsupportedMediaType, "trace", "expected application/json")
		return
	}
	const limit = 16 << 10
	data, err := io.ReadAll(io.LimitReader(r.Body, limit+1))
	if len(data) > limit {
		fail(w, http.StatusRequestEntityTooLarge, "trace", "a trace record may be at most 16 KiB")
		return
	}
	if err != nil || !validProgramTrace(data) {
		fail(w, http.StatusBadRequest, "trace", "expected a program event, span or measurement without flow or step metadata")
		return
	}
	e := Event{Kind: "trace", Session: session, Text: string(data), At: stamp()}
	// No flow transaction is held here. Acknowledge only a committed
	// record. With no instance ID the live hub won't queue it a second time.
	if err := d.Keep.recordBatch([]observation{{Event: e, birth: programBirth + session}}); err != nil {
		fail(w, http.StatusServiceUnavailable, "trace", "could not store the trace")
		return
	}
	d.hub.send(e)
	d.hub.send(Event{Kind: "indexed", At: stamp()})
	w.WriteHeader(http.StatusNoContent)
}

func validProgramTrace(data []byte) bool {
	var record struct {
		Kind, Name, SpanID string
		Flow, Step, Data   json.RawMessage
		DurationMs         *int64
	}
	if !utf8.Valid(data) || json.Unmarshal(data, &record) != nil || record.Flow != nil || record.Step != nil || strings.TrimSpace(record.Name) == "" {
		return false
	}
	switch record.Kind {
	case "event":
		return true
	case "span":
		return record.SpanID != "" && record.DurationMs != nil && *record.DurationMs >= 0
	case "measure":
		var sample struct {
			Value     *float64
			Unit, Key string
		}
		return json.Unmarshal(record.Data, &sample) == nil && sample.Value != nil && validMeasureLabels(record.Name, sample.Unit)
	}
	return false
}
