package flowd

import (
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/qoqiflow/qoqi/internal/sqldb"
)

// The console reads a compact index. Never page through the runtime's frozen
// machines to serve a list, and never send their input or result in a list.
func journalSchema(kind sqldb.Kind) string {
	name, body, serial, suffix := "TEXT", "TEXT", "INTEGER PRIMARY KEY AUTOINCREMENT", ""
	if kind == sqldb.Postgres {
		name = `TEXT COLLATE "C"`
		serial = "BIGSERIAL PRIMARY KEY"
	}
	if kind == sqldb.MySQL {
		name = "VARCHAR(255)"
		body = "LONGTEXT"
		serial = "BIGINT AUTO_INCREMENT PRIMARY KEY"
		suffix = " CHARACTER SET utf8mb4 COLLATE utf8mb4_bin"
	}
	table := func(table, columns string, indexes ...string) string {
		more := ""
		for _, index := range indexes {
			key, fields, _ := strings.Cut(index, " ")
			if kind == sqldb.MySQL {
				columns += ", INDEX " + key + " " + fields
			} else {
				more += "CREATE INDEX IF NOT EXISTS " + key + " ON " + table + fields + ";"
			}
		}
		return "CREATE TABLE IF NOT EXISTS " + table + " (" + columns + ")" + suffix + ";" + more
	}
	return table("console_index_policy", "id INTEGER PRIMARY KEY, fingerprint VARCHAR(64) NOT NULL") + table("console_runs", fmt.Sprintf(`
  program %[1]s NOT NULL, instance %[1]s NOT NULL, birth VARCHAR(64) NOT NULL,
  flow %[1]s NOT NULL, status VARCHAR(32) NOT NULL, stage %[1]s NOT NULL, version %[1]s NOT NULL,
  parent %[1]s NOT NULL, inbox INTEGER NOT NULL, retries INTEGER NOT NULL, steps INTEGER NOT NULL,
  started BIGINT NOT NULL, updated BIGINT NOT NULL, digest VARCHAR(64) NOT NULL,
  summary %[2]s NOT NULL, searchable %[2]s NOT NULL, PRIMARY KEY(program,instance)`, name, body),
		"runs_time (started,instance)", "runs_status (status,started,instance)", "runs_flow (flow,status,started)", "runs_stage (stage,started)", "runs_parent (parent)", "runs_id (instance)", "runs_updated (updated,instance)", "runs_inbox (inbox,started)", "runs_version (version,started)") +
		table("console_inputs", fmt.Sprintf(`
    program %s NOT NULL,instance %s NOT NULL, field_hash VARCHAR(64) NOT NULL,
    PRIMARY KEY(program,instance,field_hash)`, name, name), "input_value (field_hash)") +
		table("console_measures", fmt.Sprintf(`
    sample_id VARCHAR(64) PRIMARY KEY, at BIGINT NOT NULL, flow %[1]s NOT NULL,
    name %[1]s NOT NULL, unit %[1]s NOT NULL, amount DOUBLE PRECISION NOT NULL,
    program %[1]s NOT NULL DEFAULT '', attributes VARCHAR(2000) NOT NULL DEFAULT ''`, name),
			"measures_time (at)", "measures_flow (flow,at)", "measures_program (program,name,at)") +
		table("console_agent_turns", fmt.Sprintf(`
    session_key VARCHAR(64) NOT NULL, turn_no BIGINT NOT NULL, seq BIGINT NOT NULL,
    session_id %[1]s NOT NULL, model %[1]s NOT NULL, outcome %[1]s NOT NULL,
    PRIMARY KEY(session_key,turn_no)`, name), "agent_seq (seq)") +
		table("console_journal", fmt.Sprintf(`
  seq %s, instance %s NOT NULL, birth VARCHAR(64) NOT NULL,
  kind VARCHAR(32) NOT NULL, at BIGINT NOT NULL, label %s NOT NULL, step_key %s NOT NULL`, serial, name, body, body),
			"journal_instance (instance,birth,seq)", "journal_kind (kind,seq)", "journal_at (at)")
}

type observation struct {
	Event
	program       string
	birth         string
	flow          string
	initial, held bool
	retries       int
	steps         int
}

func (d *Daemon) note(id, kind, label, key string) {
	if d.Keep != nil {
		d.hub.send(Event{ID: id, Kind: kind, Text: label, Key: key, At: stamp()})
	}
}

// Accumulate events only until the next daemon tick. No database writes
// from a step callback (it may already hold a transaction).
func (d *Daemon) flushJournal() {
	if d.Keep == nil {
		return
	}
	h := d.hub
	h.mu.Lock()
	batch := h.pending
	h.pending = nil
	h.mu.Unlock()
	if len(batch) == 0 {
		return
	}
	// Release the database writer regularly, including during initial indexing.
	for len(batch) > 0 {
		n := min(200, len(batch))
		if err := d.Keep.recordBatch(batch[:n]); err == nil {
			batch = batch[n:]
			continue
		} else {
			fmt.Fprintf(d.Log, "qoqi: cannot update console history: %v\n", err)
			h.mu.Lock()
			// Re-observe the affected instances even if the store was unavailable.
			for _, e := range batch {
				if e.Instance != nil {
					delete(h.seen, e.ID)
				}
			}
			if len(batch)+len(h.pending) <= 10000 {
				h.pending = append(batch, h.pending...)
			} else {
				space := max(0, 10000-len(h.pending))
				fmt.Fprintf(d.Log, "qoqi: console history unavailable, dropped %d observations\n", len(batch)-space)
				h.pending = append(batch[len(batch)-space:], h.pending...)
			}
			h.mu.Unlock()
			return
		}
	}
	// The update can outlast the client's debounce during a large import.
	d.hub.send(Event{Kind: "indexed", At: stamp()})
}

func (k *Keep) recordBatch(batch []observation) error {
	tx, err := k.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	const writeEvent = "INSERT INTO console_journal (instance,birth,kind,at,label,step_key) VALUES (?,?,?,?,?,?)"
	insert, err := tx.Prepare(k.q(writeEvent))
	if err != nil {
		return err
	}
	defer insert.Close()
	stepRuns := map[[3]string]int64{}
	for _, e := range batch {
		if e.Kind == "output" && !k.journalOutput {
			continue
		}
		when, _ := time.Parse(time.RFC3339Nano, e.At)
		at := when.UnixMilli()
		label := e.Text
		switch e.Kind {
		case "trace":
			if err := k.recordMeasure(tx, e, at); err != nil {
				return err
			}
		case "step":
			label = e.Step
			stepRuns[[3]string{when.UTC().Format(hourLayout), e.flow, e.Step}]++
		}
		if e.Instance != nil {
			v := *e.Instance
			fields := k.indexedFields(v.Fields)
			if v.Stopped != "" {
				v.Stopped = "Stopped"
			}
			if v.Cancel != "" {
				v.Cancel = "Cancelled"
			}
			if v.Ended != "" {
				v.Ended = "Ended"
			}
			if v.Aside != "" {
				v.Aside = "Set aside"
			}
			v.Fields = nil
			v.Result = nil
			v.Undos = nil
			v.Children = nil
			data, err := json.Marshal(v)
			if err != nil {
				return err
			}
			digest := fmt.Sprintf("%x", sha256.Sum256(append(data, []byte(fmt.Sprint(e.retries, e.steps))...)))
			var previous, birth string
			var started int64
			err = tx.QueryRow(k.q("SELECT digest, birth, started FROM console_runs WHERE program=? AND instance=?"), e.program, e.ID).Scan(&previous, &birth, &started)
			if err != nil && err != sql.ErrNoRows {
				return err
			}
			if previous == digest {
				continue
			}
			first := err == sql.ErrNoRows || birth != v.Birth
			if !e.held {
				h := Happened{Instance: e.ID, Birth: v.Birth, Status: v.Status, Flow: v.Flow, Program: e.program, At: at}
				// A short flow can finish between two observations. Do not
				// invent a start for old terminal rows during initial indexing.
				if first && !e.initial && v.Status != "waiting" && v.Status != "running" {
					start := h
					start.Status = "running"
					if err := k.recordStatus(tx, start); err != nil {
						return err
					}
				}
				if err := k.recordStatus(tx, h); err != nil {
					return err
				}
			}
			if first || previous == "" {
				if err := k.indexInputs(tx, e.program, v.ID, fields); err != nil {
					return err
				}
				started = v.Started
				if started == 0 {
					if err = tx.QueryRow(k.q("SELECT COALESCE(MIN(at),?) FROM console_happened WHERE instance=? AND birth=?"), at, e.ID, v.Birth).Scan(&started); err != nil {
						return err
					}
				}
			}
			steps := 0
			for _, n := range v.Steps {
				steps += n
			}
			_, inboxes := Awaited(v)
			search := strings.ToLower(strings.Join([]string{v.ID, v.Flow, v.Stage, v.Parent, string(fields)}, " "))
			cols := "birth, flow, status, stage, version, parent, inbox, retries, steps, started, updated, digest, summary, searchable"
			_, err = tx.Exec(k.upsert("console_runs", "program, instance, "+cols, "program, instance", strings.Split(cols, ", ")...),
				e.program, e.ID, v.Birth, v.Flow, v.Status, v.Stage, strings.TrimPrefix(v.Version, "sha256:"), v.Parent, flag(v.Status == "waiting" && len(inboxes) > 0), e.retries, max(steps, e.steps), started, at, digest, string(data), search)
			if err != nil {
				return err
			}
			label = v.Status
			if v.Stage != "" {
				label += " · " + v.Stage
			}
			if v.Status == "waiting" && len(inboxes) > 0 {
				label += " · inbox " + strings.Join(inboxes, ", ")
			}
			if v.Stopped != "" {
				label += " · " + v.Stopped
			}
			if v.WakeAt == "1970-01-01T00:00:00Z" {
				label += " · ready"
			} else if v.WakeAt != "" {
				label += " · wakes " + v.WakeAt
			}
		}
		label = strings.ToValidUTF8(strings.ReplaceAll(label, "\x00", "�"), "�")
		args := []any{e.ID, e.birth, e.Kind, at, label, e.Key}
		var turn *agentActivity
		if e.Kind == "trace" && e.birth != "" {
			turn = activity(label)
		}
		var seq int64
		if turn != nil && k.kind == sqldb.Postgres {
			err = tx.QueryRow(k.q(writeEvent+" RETURNING seq"), args...).Scan(&seq)
		} else {
			var result sql.Result
			result, err = insert.Exec(args...)
			if err == nil && turn != nil {
				seq, err = result.LastInsertId()
			}
		}
		if err != nil {
			return err
		}
		if turn != nil {
			if err := k.indexTurn(tx, e, seq, turn); err != nil {
				return err
			}
		}
	}
	for key, n := range stepRuns {
		if err := k.countStep(tx, key[0], key[1], key[2], n); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Index only top-level scalar input values. Field hashes provide a portable
// equality lookup without a second copy of the raw input for each key.
func inputHash(key, value string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(key+"\x00"+value)))
}

func (k *Keep) indexInputs(tx *sql.Tx, program, id string, fields []byte) error {
	if _, err := tx.Exec(k.q("DELETE FROM console_inputs WHERE program=? AND instance=?"), program, id); err != nil {
		return err
	}
	var input map[string]any
	decoder := json.NewDecoder(strings.NewReader(string(fields)))
	decoder.UseNumber()
	if decoder.Decode(&input) != nil {
		return nil
	}
	for name, value := range input {
		if strings.HasPrefix(name, "$") {
			continue
		}
		switch value.(type) {
		case string, json.Number, bool:
			if _, err := tx.Exec(k.q("INSERT INTO console_inputs(program,instance,field_hash) VALUES(?,?,?)"), program, id, inputHash(name, fmt.Sprint(value))); err != nil {
				return err
			}
		}
	}
	return nil
}

// Only explicitly approved scalar inputs may enter either search index.
func (k *Keep) indexedFields(raw []byte) []byte {
	if len(k.searchFields) == 0 {
		return nil
	}
	var values map[string]any
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.UseNumber()
	if dec.Decode(&values) != nil {
		return nil
	}
	for name, v := range values {
		if k.searchFields[name] {
			switch v.(type) {
			case string, json.Number, bool:
				continue
			}
		}
		delete(values, name)
	}
	data, _ := json.Marshal(values)
	return data
}

// The daemon repopulates derived indexes from current instances on startup.
// Invalidate both forms together, including when upgrading a legacy database.
func (k *Keep) applyIndexPolicy() error {
	fields, _ := json.Marshal(k.searchFields)
	policy := fmt.Sprintf("%x", sha256.Sum256(append([]byte("v1:"), fields...)))
	tx, err := k.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var old string
	err = tx.QueryRow("SELECT fingerprint FROM console_index_policy WHERE id=1").Scan(&old)
	if err != nil && err != sql.ErrNoRows {
		return err
	}
	if old != policy {
		for _, q := range []string{"DELETE FROM console_inputs", "UPDATE console_runs SET searchable='', digest='', summary='{}'"} {
			if _, err = tx.Exec(q); err != nil {
				return err
			}
		}
		if old == "" {
			if _, err = tx.Exec("UPDATE console_journal SET label='Stopped' WHERE kind='instance' AND (label LIKE 'stopped%' OR label LIKE 'failed%')"); err != nil {
				return err
			}
		}
		if _, err = tx.Exec(k.upsert("console_index_policy", "id, fingerprint", "id", "fingerprint"), 1, policy); err != nil {
			return err
		}
	}
	if !k.journalOutput {
		if _, err = tx.Exec("DELETE FROM console_journal WHERE kind='output'"); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (k *Keep) pruneJournal(now time.Time) error {
	if _, err := k.db.Exec(k.q("DELETE FROM console_journal WHERE at < ?"), now.Add(-30*24*time.Hour).UnixMilli()); err != nil {
		return err
	}
	if _, err := k.db.Exec("DELETE FROM console_agent_turns WHERE NOT EXISTS (SELECT 1 FROM console_journal j WHERE j.seq=console_agent_turns.seq)"); err != nil {
		return err
	}
	// Keep numeric samples for the longest reporting window, independently
	// of the shorter retention of full trace payloads.
	if _, err := k.db.Exec(k.q("DELETE FROM console_measures WHERE at < ?"), now.AddDate(0, 0, -732).UnixMilli()); err != nil {
		return err
	}
	idle := now.Add(-sessionIdle).UnixMilli()
	_, err := k.db.Exec(k.q("DELETE FROM console_sessions WHERE expires<=? OR (last_seen<=? AND created<=?)"), now.UnixMilli(), idle, idle)
	return err
}
