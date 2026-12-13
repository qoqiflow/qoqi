package flows_test

import (
	"strings"
	"testing"
)

// json.decode reaches the fromJson of the types that read themselves
// (std.json.Decode), which std.reflect calls: one that reaches the world
// is found, and the methods of other types are not reached through it.
func TestDecodeReachesFromJson(t *testing.T) {
	got := found(t, reminder+`
struct Remote { n: Int; }
impl json.Decode for Remote {
    static fn fromJson(document: json.Json) -> Result<Remote, String> {
        http.get("https://example.com");
        return Ok(Remote { n: 1 });
    }
}

impl Flow<Void> for Reminder {
    fn run() {
        let remote = json.decode<Remote>("1");
    }
}`)
	if len(got) != 1 || !strings.HasPrefix(got[0], "F0001 7: a flow reaches the network outside a step | 'Remote::fromJson' is called by what reads Remote from JSON") {
		t.Errorf("expected fromJson reaching the network, got:\n  %s", strings.Join(got, "\n  "))
	}

	got = found(t, reminder+`
struct Local { n: Int; }
impl json.Decode for Local {
    static fn fromJson(document: json.Json) -> Result<Local, String> {
        return Ok(Local { n: document.int() ?? 0 });
    }
}
struct Tool { n: Int = 0; }
impl Tool {
    pub fn fetch() -> Int { http.get("https://example.com"); return 1; }
}
fn elsewhere() -> Int { return reflect.typeOf<Tool>().methods().len(); }

impl Flow<Void> for Reminder {
    fn run() {
        let local = json.decode<Local>("1");
    }
}`)
	if len(got) != 0 {
		t.Errorf("expected nothing found, got:\n  %s", strings.Join(got, "\n  "))
	}
}
