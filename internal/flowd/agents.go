package flowd

import (
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// Activity is a public trace convention. Only the journal owns the content.
// The index points to one observation per logical turn, even after replay.
type agentActivity struct {
	SessionID    string `json:"sessionId"`
	Index        int64  `json:"index"`
	Status       string `json:"status"`
	Tokens       int64  `json:"tokens"`
	OutputTokens int64  `json:"outputTokens"`
	Calls        int64  `json:"calls"`
	ElapsedMs    int64  `json:"elapsedMs"`
	Cost         *int64 `json:"costMicros"`
	Prompt       string `json:"prompt,omitempty"`
	Answer       string `json:"answer,omitempty"`
	Limits       struct {
		Turns   int64 `json:"turns"`
		Calls   int64 `json:"calls"`
		Output  int64 `json:"outputTokens"`
		Total   int64 `json:"totalTokens"`
		Elapsed int64 `json:"elapsedMs"`
		Cost    int64 `json:"costMicros"`
	} `json:"limits"`
	Turn struct {
		Model   string `json:"model"`
		ModelMs int64  `json:"modelMs"`
		Usage   struct {
			Input  int64 `json:"input"`
			Output int64 `json:"output"`
			Read   int64 `json:"cacheRead"`
			Write  int64 `json:"cacheWrite"`
		} `json:"usage"`
		Calls []struct {
			Name     string `json:"name"`
			Duration int64  `json:"durationMs"`
			Failed   bool   `json:"failed"`
			Input    string `json:"input,omitempty"`
			Output   string `json:"output,omitempty"`
		} `json:"calls,omitempty"`
	} `json:"turn"`
}

type agentRow struct {
	agentActivity
	Key   string `json:"key"`
	ID    string `json:"id"`
	Birth string `json:"birth"`
	At    int64  `json:"at"`
	Seq   int64  `json:"-"`
}

func activity(label string) *agentActivity {
	var rec struct {
		Kind, Name string
		Data       agentActivity
	}
	if !strings.Contains(label, "std.agent.Activity") || json.Unmarshal([]byte(label), &rec) != nil || rec.Kind != "event" || rec.Name != "std.agent.Activity" {
		return nil
	}
	a := &rec.Data
	if a.Index < 1 || a.SessionID == "" || a.Status == "" || len(a.SessionID) > 255 || len(a.Status) > 255 || len(a.Turn.Model) > 255 || strings.ContainsRune(a.SessionID+a.Status+a.Turn.Model, 0) {
		return nil
	}
	return a
}

func (k *Keep) indexTurn(tx *sql.Tx, e observation, seq int64, a *agentActivity) error {
	identity, _ := json.Marshal([]string{e.ID, e.birth, a.SessionID})
	key := fmt.Sprintf("%x", sha256.Sum256(identity))
	_, err := tx.Exec(k.insertOnce("console_agent_turns", "session_key,turn_no,seq,session_id,model,outcome", "session_key,turn_no"), key, a.Index, seq, a.SessionID, a.Turn.Model, a.Status)
	return err
}

func (d *Daemon) agents(w http.ResponseWriter, r *http.Request) {
	d.consoleRead(w, r, func(k *Keep, q url.Values) (any, error) {
		key := q.Get("key")
		sort := "sessions"
		if key != "" {
			sort = "turns"
		}
		limit, c, err := pageParams(q, sort)
		if err != nil {
			return nil, err
		}
		var f filter
		table := "console_agent_turns a JOIN console_journal j ON j.seq=a.seq"
		col := "a.seq"
		if key == "" {
			// Group before filtering so an earlier running turn cannot mask a
			// session's terminal outcome. Freeze the list while paging.
			f.add("a.seq IN (SELECT MAX(t.seq) FROM console_agent_turns t JOIN console_journal h ON h.seq=t.seq WHERE h.at<=? GROUP BY t.session_key)", c.Anchor)
			if only := q.Get("summary"); only != "" {
				f.add("a.session_key=?", only)
			}
			if v := q.Get("q"); v != "" {
				text := "%" + literal(strings.ToLower(v)) + "%"
				f.add("(LOWER(a.model) LIKE ? ESCAPE '!' OR LOWER(a.session_id) LIKE ? ESCAPE '!' OR LOWER(j.instance) LIKE ? ESCAPE '!')", text, text, text)
			}
			switch q.Get("status") {
			case "":
			case "running", "done":
				f.add("a.outcome=?", q.Get("status"))
			case "stopped":
				f.add("a.outcome NOT IN ('running','done')")
			default:
				return nil, fmt.Errorf("invalid agent status")
			}
			switch q.Get("source") {
			case "":
			case "program":
				f.add("j.instance=''")
			case "flow":
				f.add("j.instance<>''")
			default:
				return nil, fmt.Errorf("invalid agent source")
			}
			if err := f.bounds(q, "j.at"); err != nil {
				return nil, err
			}
		} else {
			f.add("a.session_key=?", key)
			col = "a.turn_no"
		}
		order, op := " DESC", "<"
		if c.Back != (key != "") {
			order, op = " ASC", ">"
		}
		p := page[agentRow]{Items: []agentRow{}}
		seek := q.Get("cursor") != ""
		rows, err := k.pageRows(r, &f, "a.session_key,j.instance,j.birth,j.at,j.label,"+col, table, []string{col}, []any{c.Value}, order, op, seek, limit, &p.Total)
		if err != nil {
			return nil, readFailure{err}
		}
		defer rows.Close()
		for rows.Next() {
			var v agentRow
			var label string
			if err := rows.Scan(&v.Key, &v.ID, &v.Birth, &v.At, &label, &v.Seq); err != nil {
				return nil, readFailure{err}
			}
			a := activity(label)
			if a == nil {
				continue
			}
			if key == "" {
				a.Prompt = ""
				a.Answer = ""
				a.Turn.Calls = nil
			}
			v.agentActivity = *a
			p.Items = append(p.Items, v)
		}
		if rows.Err() != nil {
			return nil, readFailure{rows.Err()}
		}
		finishPage(&p, limit, c, seek, func(v agentRow) cursor { return cursor{Sort: sort, Anchor: c.Anchor, Value: v.Seq} })
		return p, nil
	})
}
