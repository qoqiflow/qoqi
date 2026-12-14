package flowd

import (
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
)

// Only explicit numeric samples enter analytics. A field called "value"
// in an arbitrary event or span has no aggregation semantics.
func (k *Keep) recordMeasure(tx *sql.Tx, e observation, at int64) error {
	var record struct {
		Kind, Name string
		Data       struct {
			Value      *float64
			Unit, Key  string
			Attributes map[string]string
		}
	}
	if e.birth == "" || json.Unmarshal([]byte(e.Text), &record) != nil || record.Kind != "measure" || record.Data.Value == nil {
		return nil
	}
	name, unit := record.Name, record.Data.Unit
	attributes := ""
	if len(record.Data.Attributes) > 0 {
		attributes = attributesKey(record.Data.Attributes)
	}
	// Keep malformed or incompatible records in history without letting
	// their labels violate the common limits of the supported databases.
	if !validMeasureLabels(name, unit) || len(attributes) > 2000 {
		return nil
	}
	// The daemon supplies the execution identity. Attempts and timestamps
	// intentionally do not change the identity of a logical measurement.
	identity, _ := json.Marshal([]string{e.ID, e.birth, name, unit, record.Data.Key})
	id := fmt.Sprintf("%x", sha256.Sum256(identity))
	_, err := tx.Exec(k.insertOnce("console_measures", "sample_id, at, flow, program, name, unit, amount, attributes", "sample_id"),
		id, at, e.flow, e.program, name, unit, *record.Data.Value, attributes)
	return err
}

// MeasureTotal adds up what the instances of a program traced of a
// measure since a time, in milliseconds: what a budget is checked against.
func (k *Keep) MeasureTotal(program, name string, since int64) (float64, error) {
	var total sql.NullFloat64
	err := k.db.QueryRow(k.q("SELECT SUM(amount) FROM console_measures WHERE program = ? AND name = ? AND at >= ?"), program, name, since).Scan(&total)
	return total.Float64, err
}

func validMeasureLabels(name, unit string) bool {
	return strings.TrimSpace(name) != "" && len(name) <= 255 && len(unit) <= 255 && !strings.ContainsRune(name+unit, 0)
}

// TraceMeasureStats is a measurement traced by a program, added up over the days.
type TraceMeasureStats struct {
	Name    string  `json:"name"`
	Unit    string  `json:"unit"`
	Samples int64   `json:"samples"`
	Total   float64 `json:"total"`
}

func (k *Keep) measures(from, until int64, flow string) ([]TraceMeasureStats, error) {
	query := "SELECT name, unit, COUNT(*), SUM(amount) FROM console_measures WHERE at >= ? AND at < ?"
	args := []any{from, until}
	if flow != "" {
		query += " AND flow = ?"
		args = append(args, flow)
	}
	rows, err := k.db.Query(k.q(query+" GROUP BY name, unit ORDER BY name, unit"), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	results := []TraceMeasureStats{}
	for rows.Next() {
		var m TraceMeasureStats
		if err := rows.Scan(&m.Name, &m.Unit, &m.Samples, &m.Total); err != nil {
			return nil, err
		}
		results = append(results, m)
	}
	return results, rows.Err()
}
