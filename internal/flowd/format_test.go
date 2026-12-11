package flowd_test

import (
	"encoding/binary"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/qoqiflow/qoqi/internal/flowd"
	"github.com/qoqiflow/qoqi/internal/flowrt"
	"github.com/qoqiflow/qoqi/internal/vm"
)

// A daemon started on a store a qoqi of another bytecode format kept: it
// serves the other programs, and holds the one it cannot read, its
// instances set aside, neither run nor failed. A deploy of it takes up
// each instance its new version does as it did, played again from its
// last stage against the lock of the version before; the others stay
// aside, saying why, until a deploy that does as they did.

// olderVersion is the version a qoqi of another bytecode format gave a
// program.
const olderVersion = "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

// chat answers each message, then lets an hour pass before it listens
// again; answered is what it answers.
func chat(answered string) string {
	return `import std.flow;
import std.flow.{Flow, Inbox};
import std.time;

struct Chat {
    who: String;
    messages: Inbox<String> = flow.inbox<String>(8);
}

impl Flow<Int> for Chat {
    fn run() -> Int {
        let turns = 0;

        while true {
            stage idle;

            let said = wait self.messages.receive();

            if said == "bye" {
                return turns;
            }

            turns = turns + 1;
            answer(` + answered + `);
            wait time.after(1.hours());
        }

        return turns;
    }
}

step fn answer(text: String) {
    println("answer ${text}");
}

fn main() {}
`
}

var (
	chatV1 = chat(`said`)
	// Answers otherwise: an instance that answered has done what this
	// version would not have
	chatLoud = chat(`said + "!"`)
)

// keptByAnotherQoqi is what a qoqi of another bytecode format would have
// kept: the last deploy of the program named is of version olderVersion,
// its bytecode of format 999 in the deploy and in the store's versions,
// and so are its instances.
func keptByAnotherQoqi(t *testing.T, kept *flowrt.Memory, stores map[string]*flowrt.Memory, name string) *flowrt.Memory {
	t.Helper()
	deployed, err := kept.Deployments()
	if err != nil {
		t.Fatal(err)
	}
	older := flowrt.NewMemory()
	for _, dep := range deployed {
		if dep.Name == name {
			var pkg flowd.Package
			var lock flowrt.Lock
			if err := json.Unmarshal(dep.Package, &pkg); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(dep.Lock, &lock); err != nil {
				t.Fatal(err)
			}
			pkg.Bytecode = append([]byte(nil), pkg.Bytecode...)
			binary.LittleEndian.PutUint32(pkg.Bytecode[4:], 999)
			if _, err := vm.DeserializeChunk(pkg.Bytecode); err == nil {
				t.Fatal("the bytecode is read still")
			}
			store := stores[name]
			if err := store.PutVersion(olderVersion, pkg.Bytecode); err != nil {
				t.Fatal(err)
			}
			for _, inst := range store.List("", "") {
				if inst.Version == dep.Version {
					inst.Version = olderVersion
					if err := store.Save(inst); err != nil {
						t.Fatal(err)
					}
				}
			}
			lock.Version = olderVersion
			dep.Version = olderVersion
			dep.Package, _ = json.Marshal(pkg)
			dep.Lock, _ = json.Marshal(lock)
		}
		if _, err := older.PutDeployment(dep); err != nil {
			t.Fatal(err)
		}
	}
	return older
}

// said says whether a line of the journal has these words.
func (l *lines) said(words string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, line := range l.seen {
		if strings.Contains(line, words) {
			return true
		}
	}
	return false
}

// chatsKeptByAnotherQoqi is a store a qoqi of another bytecode format
// kept: chat, and count beside it, served; c1 answered a message and lets
// the hour pass, c2 waits for one at its stage, c3 has passed no stage.
func chatsKeptByAnotherQoqi(t *testing.T) (map[string]*flowrt.Memory, *flowrt.Memory) {
	t.Helper()
	stores, kept := map[string]*flowrt.Memory{}, flowrt.NewMemory()
	first := newEmptyDaemon(t, stores, kept)
	if status, body := first.deploy(t, false, packageOf(t, "chat", chatV1), packageOf(t, "count", strings.ReplaceAll(tally(1), "Tally", "Count"))); status != http.StatusOK {
		t.Fatalf("deploy: %d %s", status, body)
	}
	for _, id := range []string{"c1", "c2"} {
		call(t, first.d, first.server, "POST", "/api/instances", `{"flow": "Chat", "id": "`+id+`", "fields": {"who": "`+id+`"}}`)
	}
	call(t, first.d, first.server, "POST", "/api/instances/c1/inboxes/messages", `{"message": "hello", "key": "k1"}`)
	first.waitFor(t, "c1 to answer, and c2 to wait at its stage", func() bool {
		c1, _, _ := stores["chat"].Get("c1")
		c2, _, _ := stores["chat"].Get("c2")
		return c1 != nil && c1.Pass == 1 && c1.Status == flowrt.Waiting && first.out.has("answer hello") && c2 != nil && c2.Pass == 1 && c2.Status == flowrt.Waiting
	})
	first.stop()
	// c3, made as the daemon stopped: it has run nothing
	chunk, err := vm.DeserializeChunk(packageOf(t, "chat", chatV1).Bytecode)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := flowrt.New(chunk, stores["chat"], nil).Start("c3", "Chat", []byte(`{"$type": "Chat", "who": "c3"}`)); err != nil {
		t.Fatal(err)
	}
	return stores, keptByAnotherQoqi(t, kept, stores, "chat")
}

// asideOf is why an instance is set aside, as the daemon lists it.
func (e *emptyDaemon) asideOf(t *testing.T, id string) string {
	t.Helper()
	_, body := call(t, e.d, e.server, "GET", "/api/instances", "")
	var views []flowd.View
	if err := json.Unmarshal([]byte(body), &views); err != nil {
		t.Fatal(err)
	}
	for _, v := range views {
		if v.ID == id {
			return v.Aside
		}
	}
	t.Fatalf("%s is not listed: %s", id, body)
	return ""
}

func (e *emptyDaemon) sendTo(t *testing.T, id, message, key string) {
	t.Helper()
	if status, body := call(t, e.d, e.server, "POST", "/api/instances/"+id+"/inboxes/messages", `{"message": "`+message+`", "key": "`+key+`"}`); status != http.StatusOK {
		t.Fatalf("send %s to %s: %d %s", message, id, status, body)
	}
}

func TestADaemonHoldsAProgramWhoseBytecodeItCannotRead(t *testing.T) {
	stores, older := chatsKeptByAnotherQoqi(t)
	e := newEmptyDaemon(t, stores, older)

	// It starts, serves count, and says why chat is not served
	if !e.log.said("qoqi: chat was deployed with bytecode format 999, which this qoqi does not read: deploy it again (qoqi deploy); its 3 instances alive wait until then, and nothing of theirs is lost") {
		t.Errorf("expected the daemon to say why chat is not served, said %v", e.log.seen)
	}
	if len(e.d.Flows) != 1 || e.d.Flows[0] != "Count" {
		t.Fatalf("expected count served alone, got %v", e.d.Flows)
	}
	// Following the deploys of the store, it holds chat as it is
	if err := e.d.Follow(); err != nil || e.log.said("is not served here") {
		t.Errorf("following the store: %v, said %v", err, e.log.seen)
	}
	call(t, e.d, e.server, "POST", "/api/instances", `{"flow": "Count", "id": "n", "fields": {"owner": "lin"}}`)
	e.send(t, "n", "stop", "k1")
	if _, result := call(t, e.d, e.server, "GET", "/api/instances/n/result?wait=10s", ""); strings.TrimSpace(result) != `"lin 0"` {
		t.Errorf("expected count to serve its instances, got %s", result)
	}

	// Its instances are listed and shown, set aside, and nothing is done
	// of them
	for _, id := range []string{"c1", "c2", "c3"} {
		if aside := e.asideOf(t, id); !strings.Contains(aside, "chat was deployed with bytecode format 999") {
			t.Errorf("expected %s set aside, got %q", id, aside)
		}
	}
	if status, body := call(t, e.d, e.server, "GET", "/api/instances/c1", ""); status != http.StatusOK || !strings.Contains(body, `"aside": "chat was deployed with bytecode format 999`) {
		t.Errorf("c1 shown: %d %s", status, body)
	}
	if status, body := call(t, e.d, e.server, "POST", "/api/instances/c1/cancel", `{"reason": "enough"}`); status != http.StatusConflict || !strings.Contains(body, "c1 is set aside") {
		t.Errorf("a cancel of c1: %d %s", status, body)
	}

	// Dry, a deploy says which would move: each
	status, body := e.deploy(t, true, packageOf(t, "chat", chatV1))
	if status != http.StatusOK || !strings.Contains(body, `"moved": 3`) || !strings.Contains(body, `"c1"`) || !strings.Contains(body, `"c3"`) {
		t.Fatalf("a dry deploy: %d %s", status, body)
	}
	if aside := e.asideOf(t, "c1"); aside == "" {
		t.Errorf("a dry deploy took c1 up")
	}

	// Deployed, each moves, and goes on where it was
	if status, body = e.deploy(t, false, packageOf(t, "chat", chatV1)); status != http.StatusOK || !strings.Contains(body, `"moved": 3`) {
		t.Fatalf("a deploy: %d %s", status, body)
	}
	for _, id := range []string{"c1", "c2", "c3"} {
		if aside := e.asideOf(t, id); aside != "" {
			t.Errorf("expected %s taken up, got %q", id, aside)
		}
	}
	e.sendTo(t, "c2", "hi", "k2")
	e.sendTo(t, "c3", "bye", "k3")
	if _, result := call(t, e.d, e.server, "GET", "/api/instances/c3/result?wait=10s", ""); strings.TrimSpace(result) != "0" {
		t.Errorf("expected c3 to go on from its start, got %s", result)
	}
	e.waitFor(t, "c2 to answer", func() bool { return e.out.has("answer hi") })
	if e.out.has("answer hello") {
		t.Errorf("c1 answered again: %v", e.out.seen)
	}
}

func TestADeployThatDoesOtherwiseLeavesAnInstanceAside(t *testing.T) {
	stores, older := chatsKeptByAnotherQoqi(t)
	e := newEmptyDaemon(t, stores, older)

	// Dry, said before: c1 answered as the loud version would not
	status, body := e.deploy(t, true, packageOf(t, "chat", chatLoud))
	if status != http.StatusOK || !strings.Contains(body, `"moved": 2`) || !strings.Contains(body, `"id": "c1"`) || !strings.Contains(body, flowrt.ErrAskedOtherwise) {
		t.Fatalf("a dry deploy: %d %s", status, body)
	}

	// Deployed: c2 and c3 move, c1 stays aside, saying why
	if status, body = e.deploy(t, false, packageOf(t, "chat", chatLoud)); status != http.StatusOK || !strings.Contains(body, `"moved": 2`) {
		t.Fatalf("a deploy: %d %s", status, body)
	}
	if !e.log.said("chat: c1 stays on version 01234567") {
		t.Errorf("expected the daemon to say why c1 stays, said %v", e.log.seen)
	}
	aside := e.asideOf(t, "c1")
	if !strings.Contains(aside, "version 01234567 was deployed with bytecode format 999, which this qoqi does not read") || !strings.Contains(aside, flowrt.ErrAskedOtherwise) {
		t.Errorf("expected c1 set aside, asked otherwise, got %q", aside)
	}
	if e.asideOf(t, "c2") != "" || e.asideOf(t, "c3") != "" {
		t.Errorf("expected c2 and c3 taken up")
	}

	// A deploy that does as c1 did takes it up
	if status, body = e.deploy(t, false, packageOf(t, "chat", chatV1)); status != http.StatusOK {
		t.Fatalf("a deploy: %d %s", status, body)
	}
	if aside := e.asideOf(t, "c1"); aside != "" {
		t.Errorf("expected c1 taken up, got %q", aside)
	}
	if inst, _, _ := stores["chat"].Get("c1"); inst.Version == olderVersion || inst.Status != flowrt.Waiting {
		t.Errorf("expected c1 waiting on the version deployed, got %s %s %q", inst.Status, inst.Version, inst.Stopped)
	}
}

// A provider that calls the address of an inbox of an instance set aside
// is told to call again later: nothing it sends is lost.
func TestAProviderCallsAgainAnInstanceSetAside(t *testing.T) {
	stores, kept := map[string]*flowrt.Memory{}, flowrt.NewMemory()
	first := newEmptyDaemon(t, stores, kept)
	if status, body := first.deploy(t, false, packageOf(t, "hooked", hookedProgram)); status != http.StatusOK {
		t.Fatalf("deploy: %d %s", status, body)
	}
	call(t, first.d, first.server, "POST", "/api/instances", `{"flow": "Raw", "id": "r"}`)
	var address string
	first.waitFor(t, "r to give the address of its inbox", func() bool {
		_, said := call(t, first.d, first.server, "GET", "/api/instances/r", "")
		var detail flowd.Detail
		json.Unmarshal([]byte(said), &detail)
		address = detail.Hooks["events"]
		return address != ""
	})
	first.stop()

	e := newEmptyDaemon(t, stores, keptByAnotherQoqi(t, kept, stores, "hooked"))
	path := address[strings.Index(address, flowrt.HookPath):]
	req, _ := http.NewRequest("POST", e.server.URL+path, strings.NewReader(`{"job": "j1"}`))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusServiceUnavailable || resp.Header.Get("Retry-After") == "" || !strings.Contains(string(body), "set aside: hooked was deployed with bytecode format 999") {
		t.Errorf("a call of r's address: %d %q %s", resp.StatusCode, resp.Header.Get("Retry-After"), body)
	}
}
