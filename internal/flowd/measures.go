package flowd

import (
	"encoding/json"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Measures are what steps noted with flow.measure: an amount under a
// name, with its unit and the attributes that tell amounts apart, as
// OpenTelemetry's metrics have them. They are kept in the table
// qoqi_measures, written in the transaction of the step that noted them,
// so a step that runs again counts once. The console reads them; a
// collector can read the same table, whose rows already have the shape
// OpenTelemetry gives a data point.

// Measured is one amount noted by a step.
type Measured struct {
	Program    string            `json:"program"` // what the daemon served it as
	Name       string            `json:"name"`
	Amount     float64           `json:"amount"`
	Unit       string            `json:"unit"`
	Attributes map[string]string `json:"attributes"`
	At         int64             `json:"at"` // in milliseconds
}

// MeasuresBetween reads the amounts noted from from, included, to to,
// left out, in milliseconds. A database where no step measured anything
// has no table yet: nothing was noted.
func (k *Keep) MeasuresBetween(from, to int64) ([]Measured, error) {
	rows, err := k.db.Query(k.q(`SELECT program, name, amount, unit, attributes, at FROM qoqi_measures WHERE at >= ? AND at < ? ORDER BY at`), from, to)
	if err != nil {
		if noTable(err) {
			return nil, nil
		}
		return nil, err
	}
	defer rows.Close()
	var out []Measured
	for rows.Next() {
		var m Measured
		var attributes string
		if err := rows.Scan(&m.Program, &m.Name, &m.Amount, &m.Unit, &attributes, &m.At); err != nil {
			return nil, err
		}
		m.Attributes = map[string]string{}
		if attributes != "" {
			// A value that is not a text is kept as its JSON
			var raw map[string]json.RawMessage
			if json.Unmarshal([]byte(attributes), &raw) == nil {
				for key, value := range raw {
					var text string
					if json.Unmarshal(value, &text) == nil {
						m.Attributes[key] = text
					} else {
						m.Attributes[key] = string(value)
					}
				}
			}
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// noTable says an error is a table that is not there, in each database.
func noTable(err error) bool {
	text := strings.ToLower(err.Error())
	return strings.Contains(text, "no such table") || strings.Contains(text, "does not exist") || strings.Contains(text, "doesn't exist")
}

// attributesKey is the attributes as one text, the same for the same
// attributes whatever their order: what amounts are added up by.
func attributesKey(attributes map[string]string) string {
	key, _ := json.Marshal(attributes) // in the order of the keys
	return string(key)
}

// MeasureStats is a measure over the days the console shows.
type MeasureStats struct {
	Name  string          `json:"name"`
	Unit  string          `json:"unit"`
	Total float64         `json:"total"`
	Count int             `json:"count"`
	Days  []MeasureDay    `json:"days"` // each day, the first first
	By    []MeasureSeries `json:"by"`   // by attributes, the largest first
}

// MeasureDay is the amount of a measure on a day.
type MeasureDay struct {
	Day    string  `json:"day"`
	Amount float64 `json:"amount"`
}

// MeasureSeries is a measure for attributes of their own.
type MeasureSeries struct {
	Attributes map[string]string `json:"attributes"`
	Total      float64           `json:"total"`
	Count      int               `json:"count"`
}

// Measures is the answer of GET /api/measures.
type Measures struct {
	From     string         `json:"from"`
	To       string         `json:"to"`
	Program  string         `json:"program,omitempty"` // whose, or every program's
	Programs []string       `json:"programs"`          // those that noted any over the days
	Measures []MeasureStats `json:"measures"`
}

// measures answers GET /api/measures?days=7&tz=60&program=shop: each
// measure over the last days, by day where the person reading is, and by
// attributes; those of one program, or of all when none is named.
func (d *Daemon) measures(w http.ResponseWriter, r *http.Request) {
	if d.Keep == nil {
		fail(w, http.StatusNotFound, "measures", "this daemon reads no measures: it was given no store for the console")
		return
	}
	query := r.URL.Query()
	days := 7
	if n, err := strconv.Atoi(query.Get("days")); err == nil && n > 0 && n <= 366 {
		days = n
	}
	tz := 0
	if n, err := strconv.Atoi(query.Get("tz")); err == nil && n >= -14*60 && n <= 14*60 {
		tz = n
	}
	zone := time.FixedZone("", tz*60)
	now := time.Now().In(zone)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, zone)
	first := today.AddDate(0, 0, -(days - 1))
	noted, err := d.Keep.MeasuresBetween(first.UnixMilli(), now.UnixMilli()+1)
	if err != nil {
		fail(w, http.StatusInternalServerError, "keep", err.Error())
		return
	}
	program := query.Get("program")
	seen := map[string]bool{}
	programs := []string{}
	mine := noted[:0:0]
	for _, m := range noted {
		if !seen[m.Program] {
			seen[m.Program] = true
			programs = append(programs, m.Program)
		}
		if program == "" || m.Program == program {
			mine = append(mine, m)
		}
	}
	sort.Strings(programs)
	answer(w, http.StatusOK, Measures{
		From: first.Format(time.DateOnly), To: today.Format(time.DateOnly),
		Program: program, Programs: programs,
		Measures: summed(mine, first, today, zone),
	})
}

// summed adds up what was noted, by measure, day and attributes.
func summed(noted []Measured, first, last time.Time, zone *time.Location) []MeasureStats {
	type series struct {
		attributes map[string]string
		total      float64
		count      int
	}
	type measure struct {
		stats  MeasureStats
		days   map[string]int
		series map[string]*series
	}
	byName := map[string]*measure{}
	for _, m := range noted {
		got := byName[m.Name]
		if got == nil {
			got = &measure{stats: MeasureStats{Name: m.Name, Unit: m.Unit, Days: []MeasureDay{}, By: []MeasureSeries{}}, days: map[string]int{}, series: map[string]*series{}}
			for t := first; !t.After(last); t = t.AddDate(0, 0, 1) {
				got.days[t.Format(time.DateOnly)] = len(got.stats.Days)
				got.stats.Days = append(got.stats.Days, MeasureDay{Day: t.Format(time.DateOnly)})
			}
			byName[m.Name] = got
		}
		got.stats.Total += m.Amount
		got.stats.Count++
		if i, ok := got.days[time.UnixMilli(m.At).In(zone).Format(time.DateOnly)]; ok {
			got.stats.Days[i].Amount += m.Amount
		}
		key := attributesKey(m.Attributes)
		s := got.series[key]
		if s == nil {
			s = &series{attributes: m.Attributes}
			got.series[key] = s
		}
		s.total += m.Amount
		s.count++
	}
	out := []MeasureStats{}
	for _, m := range byName {
		for _, s := range m.series {
			m.stats.By = append(m.stats.By, MeasureSeries{Attributes: s.attributes, Total: s.total, Count: s.count})
		}
		sort.Slice(m.stats.By, func(i, j int) bool {
			if m.stats.By[i].Total != m.stats.By[j].Total {
				return m.stats.By[i].Total > m.stats.By[j].Total
			}
			return attributesKey(m.stats.By[i].Attributes) < attributesKey(m.stats.By[j].Attributes)
		})
		out = append(out, m.stats)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}
