package flowd

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func signedIn(t *testing.T) (*Daemon, Session, *http.Cookie) {
	t.Helper()
	d := openExplorer(t, filepath.Join(t.TempDir(), "sessions.db"))
	d.Programs = nil
	if err := d.Keep.AddUser(User{Name: "ada", Hash: "old"}); err != nil {
		t.Fatal(err)
	}
	cookie := &http.Cookie{Name: sessionCookie, Value: "test-cookie"}
	now := time.Now()
	s := Session{ID: sessionID(cookie.Value), User: "ada", Created: now.UnixMilli(), Expires: now.Add(time.Hour).UnixMilli()}
	if err := d.Keep.PutSession(s); err != nil {
		t.Fatal(err)
	}
	return d, s, cookie
}

func TestRevocationRollback(t *testing.T) {
	d, s, cookie := signedIn(t)
	k := d.Keep
	if _, err := k.db.Exec("CREATE TRIGGER refuse BEFORE DELETE ON console_sessions BEGIN SELECT RAISE(ABORT,'session store unavailable'); END"); err != nil {
		t.Fatal(err)
	}
	if k.SetPassword("ada", "new", false) == nil || k.RemoveUser("ada") == nil {
		t.Fatal("partial change accepted")
	}
	if u, err := k.User("ada"); err != nil || u.Hash != "old" {
		t.Fatal("account change not rolled back")
	}
	if _, ok := k.Session(s.ID, s.Created); !ok {
		t.Fatal("session not rolled back")
	}
	req := httptest.NewRequest("POST", "/api/auth/logout", nil)
	req.AddCookie(cookie)
	req.Header.Set(consoleHeader, "1")
	rr := httptest.NewRecorder()
	d.Handler().ServeHTTP(rr, req)
	if rr.Code != 503 || len(rr.Result().Cookies()) != 0 {
		t.Fatalf("logout %d", rr.Code)
	}
}

func TestRevocationEndsStream(t *testing.T) {
	d, s, cookie := signedIn(t)
	server := httptest.NewServer(d.Handler())
	defer server.Close()
	req, _ := http.NewRequest("GET", server.URL+"/api/events", nil)
	req.AddCookie(cookie)
	client := http.Client{Timeout: 3 * time.Second}
	res, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		t.Fatal(res.Status)
	}
	if err = d.Keep.SetPassword("ada", "new", false); err != nil {
		t.Fatal(err)
	}
	if _, err = io.ReadAll(res.Body); err != nil {
		t.Fatal(err)
	}
	if _, ok := d.Keep.Session(s.ID, s.Created); ok {
		t.Fatal("session still valid")
	}
}

func TestIdleAndOrphanSessions(t *testing.T) {
	d, s, _ := signedIn(t)
	k := d.Keep
	if _, ok := k.Session(s.ID, s.Created+sessionIdle.Milliseconds()-1); !ok {
		t.Fatal("expired early")
	}
	if _, ok := k.Session(s.ID, s.Created+sessionIdle.Milliseconds()); ok {
		t.Fatal("passive read renewed idle session")
	}
	if _, err := k.db.Exec("DELETE FROM console_users"); err != nil {
		t.Fatal(err)
	}
	if _, ok := k.Session(s.ID, s.Created); ok {
		t.Fatal("orphan accepted")
	}
}

func TestConsolePrivacy(t *testing.T) {
	file := filepath.Join(t.TempDir(), "console.db")
	t.Setenv("QOQI_SEARCH_FIELDS", "city,nested")
	t.Setenv("QOQI_JOURNAL_OUTPUT", "1")
	d := openExplorer(t, file)
	v := &View{ID: "job", Birth: "b", Flow: "Job", Status: "stopped", Stopped: "private", Fields: json.RawMessage(`{"city":"Douala","nested":{"city":"private"},"email":"private"}`)}
	batch := []observation{{Event: Event{Instance: v, ID: v.ID, At: stamp(), Kind: "instance"}, program: "sample", birth: "b"}, {Event: Event{ID: v.ID, At: stamp(), Kind: "output", Text: "private"}}}
	if err := d.Keep.recordBatch(batch); err != nil {
		t.Fatal(err)
	}
	check := func(k *Keep, enabled bool) {
		var search, summary string
		if err := k.db.QueryRow("SELECT searchable,summary FROM console_runs").Scan(&search, &summary); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(search+summary, "private") || strings.Contains(search, "douala") != enabled {
			t.Fatalf("unexpected index %s %s", search, summary)
		}
		for _, q := range []string{"SELECT count(*) FROM console_inputs", "SELECT count(*) FROM console_journal WHERE kind='output'"} {
			var n int
			if err := k.db.QueryRow(q).Scan(&n); err != nil || n != flag(enabled) {
				t.Fatal(q, n, err)
			}
		}
	}
	check(d.Keep, true)
	d.Keep.db.Close()
	t.Setenv("QOQI_SEARCH_FIELDS", "")
	t.Setenv("QOQI_JOURNAL_OUTPUT", "")
	k := openExplorer(t, file).Keep
	check(k, false)
	if err := k.recordBatch(batch); err != nil {
		t.Fatal(err)
	}
	check(k, false)
	if err := k.pruneJournal(time.Now().Add(31 * 24 * time.Hour)); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := k.db.QueryRow("SELECT COUNT(*) FROM console_journal").Scan(&n); err != nil || n != 0 {
		t.Fatal(n, err)
	}
}

func TestRestoreRequiresFreshPassword(t *testing.T) {
	k := openExplorer(t, filepath.Join(t.TempDir(), "restored.db")).Keep
	if _, err := k.db.Exec("CREATE TABLE console_require_bootstrap (id INTEGER PRIMARY KEY)"); err != nil {
		t.Fatal(err)
	}
	if _, err := k.EnsureAdmin(1); err == nil {
		t.Fatal("development password allowed on reset")
	}
}

func TestAuditTargets(t *testing.T) {
	d, _, cookie := signedIn(t)
	var log strings.Builder
	d.Log = &log
	req := httptest.NewRequest("POST", "/api/users", strings.NewReader(`{"name":"newuser","password":"private-password"}`))
	req.AddCookie(cookie)
	req.Header.Set(consoleHeader, "1")
	rr := httptest.NewRecorder()
	d.Handler().ServeHTTP(rr, req)
	if rr.Code != 201 || !strings.Contains(log.String(), `actor="ada" route="POST /api/users" user="newuser"`) || strings.Contains(log.String(), "private-password") {
		t.Fatal(rr.Code, log.String())
	}
}
