package flowd

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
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
// so a step that runs again counts once. The console reads them, and an
// exporter sends them to an OpenTelemetry collector, as OTLP over HTTP.

// Measured is one amount noted by a step.
type Measured struct {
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
	rows, err := k.db.Query(k.q(`SELECT name, amount, unit, attributes, at FROM qoqi_measures WHERE at >= ? AND at < ? ORDER BY at`), from, to)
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
		if err := rows.Scan(&m.Name, &m.Amount, &m.Unit, &attributes, &m.At); err != nil {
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
	Measures []MeasureStats `json:"measures"`
	// Exported says where the measures are sent, an OpenTelemetry
	// collector, if they are
	Exported string `json:"exported,omitempty"`
}

// measures answers GET /api/measures?days=7&tz=60: each measure over the
// last days, by day where the person reading is, and by attributes.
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
	out := Measures{From: first.Format(time.DateOnly), To: today.Format(time.DateOnly), Measures: summed(noted, first, today, zone)}
	if d.Export != nil {
		out.Exported = d.Export.Endpoint
	}
	answer(w, http.StatusOK, out)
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

// ---- To OpenTelemetry ----

// Export sends the measures to an OpenTelemetry collector: OTLP over
// HTTP, in JSON, each measure a sum of the amounts noted since the last
// send (delta temporality), by its attributes.
type Export struct {
	Endpoint string            // where the metrics go: http://collector:4318/v1/metrics
	Headers  map[string]string // sent with them: an API key
	Service  string            // service.name of the resource
	Interval time.Duration     // how often they are sent
	Client   *http.Client

	sent int64 // what was noted before this was sent, in milliseconds
}

// ExportFromEnv is the export OpenTelemetry's own variables say, or nil:
// OTEL_EXPORTER_OTLP_METRICS_ENDPOINT, or OTEL_EXPORTER_OTLP_ENDPOINT
// with /v1/metrics after it; OTEL_EXPORTER_OTLP_HEADERS (key=value,...),
// OTEL_SERVICE_NAME (qoqi), OTEL_METRIC_EXPORT_INTERVAL (milliseconds,
// 60000).
func ExportFromEnv(getenv func(string) string) *Export {
	endpoint := getenv("OTEL_EXPORTER_OTLP_METRICS_ENDPOINT")
	if endpoint == "" {
		if base := getenv("OTEL_EXPORTER_OTLP_ENDPOINT"); base != "" {
			endpoint = strings.TrimSuffix(base, "/") + "/v1/metrics"
		}
	}
	if endpoint == "" {
		return nil
	}
	e := &Export{Endpoint: endpoint, Headers: map[string]string{}, Service: "qoqi", Interval: time.Minute}
	for _, pair := range strings.Split(getenv("OTEL_EXPORTER_OTLP_HEADERS"), ",") {
		if key, value, ok := strings.Cut(pair, "="); ok && strings.TrimSpace(key) != "" {
			e.Headers[strings.TrimSpace(key)] = strings.TrimSpace(value)
		}
	}
	if name := getenv("OTEL_SERVICE_NAME"); name != "" {
		e.Service = name
	}
	if ms, err := strconv.Atoi(getenv("OTEL_METRIC_EXPORT_INTERVAL")); err == nil && ms > 0 {
		e.Interval = time.Duration(ms) * time.Millisecond
	}
	return e
}

// Since sets where the next send starts: what was noted from then on.
func (e *Export) Since(t time.Time) { e.sent = t.UnixMilli() }

// lag is how long before now a send stops: a step's transaction, stamped
// before it commits, is read once it has
const lag = 30 * time.Second

// Exporting sends the measures every interval, until ctx is done. What
// was noted before it started is not sent: a collector has it already,
// or never wanted it.
func (d *Daemon) Exporting(ctx context.Context) {
	e := d.Export
	if e == nil || d.Keep == nil {
		return
	}
	e.Since(time.Now().Add(-lag))
	timer := time.NewTicker(e.Interval)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		if err := d.ExportNow(ctx, time.Now().Add(-lag)); err != nil {
			fmt.Fprintf(d.Log, "qoqi: the measures were not sent to %s: %v\n", e.Endpoint, err)
		}
	}
}

// ExportNow sends what was noted since the last send, before until. A
// send that fails is tried again with the next, its amounts with it.
func (d *Daemon) ExportNow(ctx context.Context, until time.Time) error {
	e := d.Export
	to := until.UnixMilli()
	if to <= e.sent {
		return nil
	}
	noted, err := d.Keep.MeasuresBetween(e.sent, to)
	if err != nil {
		return err
	}
	if len(noted) > 0 {
		body, err := json.Marshal(otlpOf(e.Service, noted, e.sent, to))
		if err != nil {
			return err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.Endpoint, bytes.NewReader(body))
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", "application/json")
		for key, value := range e.Headers {
			req.Header.Set(key, value)
		}
		client := e.Client
		if client == nil {
			client = &http.Client{Timeout: 30 * time.Second}
		}
		resp, err := client.Do(req)
		if err != nil {
			return err
		}
		said, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		resp.Body.Close()
		if resp.StatusCode/100 != 2 {
			return fmt.Errorf("%s: %s", resp.Status, strings.TrimSpace(string(said)))
		}
	}
	e.sent = to
	return nil
}

// The JSON of OTLP's ExportMetricsServiceRequest, as much of it as is
// written.
type (
	otlpRequest struct {
		ResourceMetrics []otlpResourceMetrics `json:"resourceMetrics"`
	}
	otlpResourceMetrics struct {
		Resource     otlpResource       `json:"resource"`
		ScopeMetrics []otlpScopeMetrics `json:"scopeMetrics"`
	}
	otlpResource struct {
		Attributes []otlpKeyValue `json:"attributes"`
	}
	otlpScopeMetrics struct {
		Scope   otlpScope    `json:"scope"`
		Metrics []otlpMetric `json:"metrics"`
	}
	otlpScope struct {
		Name string `json:"name"`
	}
	otlpMetric struct {
		Name string  `json:"name"`
		Unit string  `json:"unit,omitempty"`
		Sum  otlpSum `json:"sum"`
	}
	otlpSum struct {
		DataPoints             []otlpDataPoint `json:"dataPoints"`
		AggregationTemporality int             `json:"aggregationTemporality"` // 1, delta
		IsMonotonic            bool            `json:"isMonotonic"`
	}
	otlpDataPoint struct {
		Attributes        []otlpKeyValue `json:"attributes"`
		StartTimeUnixNano string         `json:"startTimeUnixNano"`
		TimeUnixNano      string         `json:"timeUnixNano"`
		AsDouble          float64        `json:"asDouble"`
	}
	otlpKeyValue struct {
		Key   string    `json:"key"`
		Value otlpValue `json:"value"`
	}
	otlpValue struct {
		StringValue string `json:"stringValue"`
	}
)

// otlpOf is what was noted from from to to, as OTLP: a sum for each
// measure, a data point for each of its attributes.
func otlpOf(service string, noted []Measured, from, to int64) otlpRequest {
	start, end := strconv.FormatInt(from*1e6, 10), strconv.FormatInt(to*1e6, 10)
	type point struct {
		attributes map[string]string
		amount     float64
	}
	type metric struct {
		unit     string
		points   map[string]*point
		negative bool
	}
	metrics := map[string]*metric{}
	for _, m := range noted {
		got := metrics[m.Name]
		if got == nil {
			got = &metric{unit: m.Unit, points: map[string]*point{}}
			metrics[m.Name] = got
		}
		key := attributesKey(m.Attributes)
		p := got.points[key]
		if p == nil {
			p = &point{attributes: m.Attributes}
			got.points[key] = p
		}
		p.amount += m.Amount
		got.negative = got.negative || m.Amount < 0
	}
	names := make([]string, 0, len(metrics))
	for name := range metrics {
		names = append(names, name)
	}
	sort.Strings(names)
	scope := otlpScopeMetrics{Scope: otlpScope{Name: "qoqi"}}
	for _, name := range names {
		m := metrics[name]
		keys := make([]string, 0, len(m.points))
		for key := range m.points {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		sum := otlpSum{AggregationTemporality: 1, IsMonotonic: !m.negative}
		for _, key := range keys {
			p := m.points[key]
			sum.DataPoints = append(sum.DataPoints, otlpDataPoint{Attributes: keyValues(p.attributes), StartTimeUnixNano: start, TimeUnixNano: end, AsDouble: p.amount})
		}
		scope.Metrics = append(scope.Metrics, otlpMetric{Name: name, Unit: m.unit, Sum: sum})
	}
	return otlpRequest{ResourceMetrics: []otlpResourceMetrics{{
		Resource:     otlpResource{Attributes: []otlpKeyValue{{Key: "service.name", Value: otlpValue{StringValue: service}}}},
		ScopeMetrics: []otlpScopeMetrics{scope},
	}}}
}

func keyValues(attributes map[string]string) []otlpKeyValue {
	keys := make([]string, 0, len(attributes))
	for key := range attributes {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	out := []otlpKeyValue{}
	for _, key := range keys {
		out = append(out, otlpKeyValue{Key: key, Value: otlpValue{StringValue: attributes[key]}})
	}
	return out
}
