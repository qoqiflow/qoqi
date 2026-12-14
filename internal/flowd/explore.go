package flowd

import (
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Keep /api/instances compatible with the CLI. The console has a separate,
// bounded read model with seek pagination (including ties across programs).
type runRow struct {
	View
	Program    string `json:"program"`
	Updated    int64  `json:"updated"`
	StepsCount int64  `json:"stepCount"`
	Retries    int64  `json:"retries"`
	Duration   int64  `json:"duration"`
}
type historyRow struct {
	Session string `json:"session,omitempty"`
	Seq     int64  `json:"seq"`
	ID      string `json:"id"`
	Birth   string `json:"birth"`
	At      int64  `json:"at"`
	Kind    string `json:"kind"`
	Label   string `json:"label"`
	Key     string `json:"key,omitempty"`
}
type cursor struct {
	Sort        string
	Value       int64
	ID, Program string
	Anchor      int64
	Back        bool
}

func (c cursor) encode() string {
	b, _ := json.Marshal(c)
	return base64.RawURLEncoding.EncodeToString(b)
}

type filter struct {
	clauses []string
	args    []any
}

func (f *filter) add(s string, args ...any) {
	f.clauses = append(f.clauses, s)
	f.args = append(f.args, args...)
}
func (f filter) where() string {
	if len(f.clauses) == 0 {
		return ""
	}
	return " WHERE " + strings.Join(f.clauses, " AND ")
}
func (f *filter) in(col string, values []string) {
	if len(values) == 0 {
		f.add("1=0")
		return
	}
	f.add(col + " IN (" + strings.TrimSuffix(strings.Repeat("?,", len(values)), ",") + ")")
	for _, v := range values {
		f.args = append(f.args, v)
	}
}
func (d *Daemon) scope() filter {
	programs := []string{}
	for _, p := range d.programs() {
		programs = append(programs, p.Name)
	}
	for _, p := range d.helds() {
		programs = append(programs, p.Name)
	}
	var f filter
	f.in("program", programs)
	return f
}

func literal(s string) string { return strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(s) }
func number(q url.Values, key string, def, max int64) (int64, error) {
	if q.Get(key) == "" {
		return def, nil
	}
	v, err := strconv.ParseInt(q.Get(key), 10, 64)
	if err != nil || v < 0 || v > max {
		return 0, fmt.Errorf("invalid %s", key)
	}
	return v, nil
}
func (f *filter) bounds(q url.Values, col string) error {
	for _, key := range []string{"from", "to"} {
		if q.Get(key) == "" {
			continue
		}
		n, err := number(q, key, 0, 253402300799999)
		if err != nil {
			return err
		}
		if key == "from" {
			f.add(col+" >= ?", n)
		} else {
			f.add(col+" < ?", n)
		}
	}
	return nil
}
func pageParams(q url.Values, sort string) (int, cursor, error) {
	c := cursor{Sort: sort, Anchor: time.Now().UnixMilli()}
	limit, err := number(q, "limit", 25, 100)
	if err != nil || limit < 1 {
		return 0, c, fmt.Errorf("limit must be between 1 and 100")
	}
	if raw := q.Get("cursor"); raw != "" {
		b, err := base64.RawURLEncoding.DecodeString(raw)
		if err != nil || len(b) > 4096 || json.Unmarshal(b, &c) != nil || c.Sort != sort || c.Anchor < 1 || c.Anchor > 253402300799999 {
			return 0, c, fmt.Errorf("invalid cursor")
		}
	}
	return int(limit), c, nil
}

type page[T any] struct {
	Items    []T    `json:"items"`
	Next     string `json:"next,omitempty"`
	Previous string `json:"previous,omitempty"`
	Total    int64  `json:"total"`
}

func finishPage[T any](p *page[T], limit int, c cursor, hasCursor bool, key func(T) cursor) {
	more := len(p.Items) > limit
	if more {
		p.Items = p.Items[:limit]
	}
	if c.Back {
		for i, j := 0, len(p.Items)-1; i < j; i, j = i+1, j-1 {
			p.Items[i], p.Items[j] = p.Items[j], p.Items[i]
		}
		more, hasCursor = hasCursor, more
	}
	if len(p.Items) == 0 {
		return
	}
	if hasCursor {
		prev := key(p.Items[0])
		prev.Back = true
		p.Previous = prev.encode()
	}
	if more {
		next := key(p.Items[len(p.Items)-1])
		next.Back = false
		p.Next = next.encode()
	}
}
func (d *Daemon) consoleRead(w http.ResponseWriter, r *http.Request, fn func(*Keep, url.Values) (any, error)) {
	if d.Keep == nil {
		fail(w, 404, "console", "console storage is disabled")
		return
	}
	value, err := fn(d.Keep, r.URL.Query())
	if err != nil {
		if _, ok := err.(readFailure); ok {
			fmt.Fprintln(d.Log, err)
			fail(w, 500, "store", "could not read console data")
		} else {
			fail(w, 400, "query", err.Error())
		}
		return
	}
	answer(w, 200, value)
}

type readFailure struct{ error }

func (d *Daemon) runCounts(w http.ResponseWriter, r *http.Request) {
	d.consoleRead(w, r, func(k *Keep, q url.Values) (any, error) {
		f := d.scope()
		rows, err := k.db.QueryContext(r.Context(), k.q("SELECT flow,status,COUNT(*),SUM(inbox) FROM console_runs"+f.where()+" GROUP BY flow,status"), f.args...)
		if err != nil {
			return nil, readFailure{err}
		}
		defer rows.Close()
		counts := map[string]map[string]int{}
		inbox := 0
		for rows.Next() {
			var flow, status string
			var n, i int
			if err := rows.Scan(&flow, &status, &n, &i); err != nil {
				return nil, readFailure{err}
			}
			if counts[flow] == nil {
				counts[flow] = map[string]int{}
			}
			counts[flow][status] = n
			inbox += i
		}
		if rows.Err() != nil {
			return nil, readFailure{rows.Err()}
		}
		return map[string]any{"flows": counts, "inbox": inbox}, nil
	})
}
func (d *Daemon) runs(w http.ResponseWriter, r *http.Request) {
	d.consoleRead(w, r, func(k *Keep, q url.Values) (any, error) {
		sort := q.Get("sort")
		if sort == "" {
			sort = "-started"
		}
		limit, c, err := pageParams(q, sort)
		if err != nil {
			return nil, err
		}
		column := strings.TrimPrefix(sort, "-")
		duration := fmt.Sprintf("(CASE WHEN status IN ('done','failed') THEN updated ELSE %d END - started)", c.Anchor)
		expr := column
		switch column {
		case "started", "updated", "steps", "retries", "instance":
		case "duration":
			expr = duration
		default:
			return nil, fmt.Errorf("unknown sort")
		}
		f := d.scope()
		for _, col := range []string{"flow", "stage", "parent", "instance"} {
			if v := q.Get(col); v != "" {
				f.add(col+" = ?", v)
			}
		}
		if v := q.Get("status"); v != "" {
			statuses := strings.Split(v, ",")
			if len(statuses) > 5 {
				return nil, fmt.Errorf("too many statuses")
			}
			for _, s := range statuses {
				switch s {
				case "waiting", "running", "stopped", "failed", "done":
				default:
					return nil, fmt.Errorf("unknown status")
				}
			}
			f.in("status", statuses)
		}
		if field := q.Get("field"); field != "" {
			name, value, ok := strings.Cut(field, "=")
			if !ok || name == "" {
				return nil, fmt.Errorf("use field=name=value")
			}
			f.add("(program,instance) IN (SELECT program,instance FROM console_inputs WHERE field_hash=?)", inputHash(name, value))
		}
		if q.Get("inbox") == "1" {
			f.add("inbox=1")
		}
		if v := q.Get("version"); v != "" {
			f.add("version LIKE ? ESCAPE '!'", literal(strings.TrimPrefix(v, "sha256:"))+"%")
		}
		if v := strings.TrimSpace(q.Get("q")); v != "" {
			f.add("searchable LIKE ? ESCAPE '!'", "%"+literal(strings.ToLower(v))+"%")
		}
		if err = f.bounds(q, "started"); err != nil {
			return nil, err
		}
		if n, err := number(q, "minRetries", 0, 1000000); err != nil {
			return nil, err
		} else if n > 0 {
			f.add("retries>=?", n)
		}
		if n, err := number(q, "minDuration", 0, 253402300799999); err != nil {
			return nil, err
		} else if n > 0 {
			f.add(duration+">=?", n)
		}
		p := page[runRow]{Items: []runRow{}}
		order, op := " ASC", ">"
		if strings.HasPrefix(sort, "-") != c.Back {
			order, op = " DESC", "<"
		}
		keys := []string{expr, "instance", "program"}
		vals := []any{c.Value, c.ID, c.Program}
		if column == "instance" {
			keys = keys[1:]
			vals = vals[1:]
		}
		hasCursor := q.Get("cursor") != ""
		if hasCursor {
			f.add("started<=?", c.Anchor)
		}
		rows, err := k.pageRows(r, &f, "summary,program,started,updated,steps,retries,"+duration, "console_runs", keys, vals, order, op, hasCursor, limit, &p.Total)
		if err != nil {
			return nil, readFailure{err}
		}
		defer rows.Close()
		for rows.Next() {
			var item runRow
			var raw string
			var started int64
			if err = rows.Scan(&raw, &item.Program, &started, &item.Updated, &item.StepsCount, &item.Retries, &item.Duration); err != nil {
				return nil, readFailure{err}
			}
			if err = json.Unmarshal([]byte(raw), &item.View); err != nil {
				return nil, readFailure{err}
			}
			item.Started = started
			p.Items = append(p.Items, item)
		}
		if rows.Err() != nil {
			return nil, readFailure{rows.Err()}
		}
		finishPage(&p, limit, c, hasCursor, func(v runRow) cursor {
			n := map[string]int64{"started": v.Started, "updated": v.Updated, "duration": v.Duration, "steps": v.StepsCount, "retries": v.Retries}[column]
			return cursor{Sort: sort, Anchor: c.Anchor, Value: n, ID: v.ID, Program: v.Program}
		})
		return p, nil
	})
}

func (k *Keep) pageRows(r *http.Request, f *filter, cols, table string, keys []string, vals []any, order, op string, seek bool, limit int, total *int64) (*sql.Rows, error) {
	if err := k.db.QueryRowContext(r.Context(), k.q("SELECT COUNT(*) FROM "+table+f.where()), f.args...).Scan(total); err != nil {
		return nil, err
	}
	if seek {
		if len(keys) == 1 {
			f.add(keys[0]+op+"?", vals[0])
		} else {
			f.add("("+strings.Join(keys, ",")+")"+op+"("+strings.TrimSuffix(strings.Repeat("?,", len(keys)), ",")+")", vals...)
		}
	}
	query := "SELECT " + cols + " FROM " + table + f.where() + " ORDER BY " + strings.Join(keys, order+",") + order + " LIMIT ?"
	return k.db.QueryContext(r.Context(), k.q(query), append(f.args, limit+1)...)
}

func (d *Daemon) journal(w http.ResponseWriter, r *http.Request) {
	d.consoleRead(w, r, func(k *Keep, q url.Values) (any, error) {
		limit, c, err := pageParams(q, "history")
		if err != nil {
			return nil, err
		}
		var f filter
		switch q.Get("source") {
		case "":
		case "program":
			f.add("instance=''")
		case "flow":
			f.add("instance<>''")
		default:
			return nil, fmt.Errorf("unknown event source")
		}
		if session := q.Get("session"); session != "" {
			if !programSession.MatchString(session) {
				return nil, fmt.Errorf("invalid program session")
			}
			f.add("instance='' AND birth=?", programBirth+session)
		}
		for _, col := range []string{"instance", "birth", "kind"} {
			if v := q.Get(col); v != "" {
				f.add(col+"=?", v)
			}
		}
		if v := q.Get("q"); v != "" {
			text := "%" + literal(strings.ToLower(v)) + "%"
			f.add("(LOWER(label) LIKE ? ESCAPE '!' OR LOWER(instance) LIKE ? ESCAPE '!')", text, text)
		}
		if err = f.bounds(q, "at"); err != nil {
			return nil, err
		}
		p := page[historyRow]{Items: []historyRow{}}
		order, op := " DESC", "<"
		if c.Back {
			order, op = " ASC", ">"
		}
		seek := q.Get("cursor") != ""
		if seek {
			f.add("at<=?", c.Anchor)
		}
		rows, err := k.pageRows(r, &f, "seq,instance,birth,at,kind,label,step_key", "console_journal", []string{"seq"}, []any{c.Value}, order, op, seek, limit, &p.Total)
		if err != nil {
			return nil, readFailure{err}
		}
		defer rows.Close()
		for rows.Next() {
			var v historyRow
			if err := rows.Scan(&v.Seq, &v.ID, &v.Birth, &v.At, &v.Kind, &v.Label, &v.Key); err != nil {
				return nil, readFailure{err}
			}
			if v.ID == "" && strings.HasPrefix(v.Birth, programBirth) {
				v.Session = strings.TrimPrefix(v.Birth, programBirth)
				v.Birth = ""
			}
			p.Items = append(p.Items, v)
		}
		if rows.Err() != nil {
			return nil, readFailure{rows.Err()}
		}
		finishPage(&p, limit, c, seek, func(v historyRow) cursor { return cursor{Sort: "history", Anchor: c.Anchor, Value: v.Seq} })
		return p, nil
	})
}
