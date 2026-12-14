package flowd_test

import (
	"errors"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/qoqiflow/qoqi/internal/flowd"
	"github.com/qoqiflow/qoqi/internal/flowrt"
)

type publicationStore struct {
	*flowrt.Memory
	fail bool
	miss bool
}

func (s *publicationStore) PutDeployment(d flowrt.Deployed) (int64, error) {
	if s.fail {
		return 0, errors.New("write failed")
	}
	return s.Memory.PutDeployment(d)
}

func (s *publicationStore) Deploy(seq int64) (flowrt.Deployed, bool) {
	if s.miss {
		return flowrt.Deployed{}, false
	}
	return s.Memory.Deploy(seq)
}

func publicationDaemon(t *testing.T, s *publicationStore) *flowd.Daemon {
	d, err := flowd.NewOf(nil)
	if err != nil {
		t.Fatal(err)
	}
	d.Deployments = s
	d.Open = func(string) (flowrt.Store, error) { return flowrt.NewMemory(), nil }
	return d
}

func TestFailedPublicationKeepsPreviousVersion(t *testing.T) {
	s := &publicationStore{Memory: flowrt.NewMemory()}
	d := publicationDaemon(t, s)
	r, err := d.Deploy(packageOf(t, "tally", tally(1)), false)
	if err != nil {
		t.Fatal(err)
	}
	s.fail = true
	_, err = d.Deploy(packageOf(t, "tally", tally(2)), false)
	if err == nil {
		t.Fatal("error expected")
	}
	if got := d.Programs[0].Runtime.Newest().Fingerprint(); got != r.Version {
		t.Fatalf("after %v served %.15s but stored %.15s", err, got, r.Version)
	}
}

func TestFollowRetriesMissedPackage(t *testing.T) {
	s := &publicationStore{Memory: flowrt.NewMemory()}
	a := publicationDaemon(t, s)
	b := publicationDaemon(t, s)
	if _, err := a.Deploy(packageOf(t, "tally", tally(1)), false); err != nil {
		t.Fatal(err)
	}
	s.miss = true
	b.Follow()
	s.miss = false
	for range 5 {
		if err := b.Follow(); err != nil {
			t.Fatal(err)
		}
	}
	if len(b.Programs) != 1 {
		t.Fatal("still no program after 5 retries")
	}
}

func TestMergedProgramsKeepTheirOwnRecordTypes(t *testing.T) {
	east := packageOf(t, "east", `import std.flow.{Flow};
 struct Record { count:Int; }
 struct East { data:Record; }
 impl Flow<Int> for East { fn run() -> Int {return self.data.count;} }
 fn main(){}`).Schema
	west := packageOf(t, "west", `import std.flow.{Flow, Inbox};
 struct Record { city:String; }
 struct West { data:Record; reply: Inbox<Record> = flow.inbox<Record>(1); }
 impl Flow<String> for West { fn run() -> String {return self.data.city;} }
 fn main(){}`).Schema
	for _, schemas := range [][]*flowd.Schema{{east, west}, {west, east}} {
		s := flowd.MergeSchemas("", schemas)
		if _, err := s.Conform("East", []byte(`{"data":{"count":1}}`)); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Conform("West", []byte(`{"data":{"city":"Douala"}}`)); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Conform("West", []byte(`{"data":{"count":1}}`)); err == nil {
			t.Fatal("East's Record accepted in West")
		}
		if _, err := s.ConformMessage("West", "reply", []byte(`{"city":"Douala"}`)); err != nil {
			t.Fatal(err)
		}
	}
}

func TestInboxUsesPinnedVersion(t *testing.T) {
	s := &publicationStore{Memory: flowrt.NewMemory()}
	d := publicationDaemon(t, s)
	v1 := packageOf(t, "tally", tally(1))
	if _, err := d.Deploy(v1, false); err != nil {
		t.Fatal(err)
	}
	rt := d.Programs[0].Runtime
	inst, err := rt.Start("old", "Tally", []byte(`{"$type":"Tally","owner":"a"}`))
	if err != nil {
		t.Fatal(err)
	}
	v2 := packageOf(t, "tally", tally(2))
	// Simulate an inbox definition changing between two deployment packages.
	v2.Schema.Flows[0].Inboxes[0].Type.Elem = &flowd.Type{Kind: "int", Text: "Int"}
	if _, err = d.Deploy(v2, false); err != nil {
		t.Fatal(err)
	}
	// Keep this instance pinned even if automatic migration could move it.
	if err = rt.Store.Save(inst); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(d.Handler())
	defer server.Close()
	const path = "/api/instances/old/inboxes/notes"
	if status, body := call(t, d, server, "POST", path, `{"message":3}`); status != 400 {
		t.Fatalf("new schema used: %d %s", status, body)
	}
	if status, body := call(t, d, server, "POST", path, `{"message":"hello"}`); status != 200 {
		t.Fatalf("old schema ignored: %d %s", status, body)
	}
	if status, body := call(t, d, server, "GET", "/api/instances/old", ""); status != 200 || !strings.Contains(body, `"pinnedSchema"`) {
		t.Fatalf("detail: %d %s", status, body)
	}
	s.miss = true
	if status, body := call(t, d, server, "POST", path, `{"message":3}`); status != 503 {
		t.Fatalf("unavailable schema: %d %s", status, body)
	}
}
