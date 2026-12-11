package stdlib_test

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

// Files go to and come from a server as they are read, whatever is in
// them and however large: a body, a part of a form, a download.
func TestHttpFilesAndForms(t *testing.T) {
	dir := t.TempDir()
	// Every byte, NUL included, then more than a body held in memory may weigh
	clip := bytes.Repeat([]byte{0, 1, 2, 255, 'q'}, 8<<20)
	for i := range 256 {
		clip[i] = byte(i)
	}
	clipPath := filepath.Join(dir, "clip.mp4")
	if err := os.WriteFile(clipPath, clip, 0o600); err != nil {
		t.Fatal(err)
	}
	sum := fmt.Sprintf("%x", sha256.Sum256(clip))

	origin := http.NewServeMux()
	origin.HandleFunc("/upload", func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		fmt.Fprintf(w, "%s %d %s %x", r.Header.Get("Content-Type"), r.ContentLength, r.Method, sha256.Sum256(body))
	})
	origin.HandleFunc("/form", func(w http.ResponseWriter, r *http.Request) {
		known := r.ContentLength
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		file, header, err := r.FormFile("video")
		if err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		body, _ := io.ReadAll(file)
		fmt.Fprintf(w, "%s|%s|%s|%s|%t|%x", r.FormValue("title"), r.FormValue("empty"), header.Filename,
			header.Header.Get("Content-Type"), known > 0, sha256.Sum256(body))
	})
	origin.HandleFunc("/fields", func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		fmt.Fprintf(w, "%s %s %s", r.Header.Get("Content-Type"), r.PostForm.Get("grant type"), r.PostForm.Get("scope"))
	})
	origin.HandleFunc("/clip", func(w http.ResponseWriter, r *http.Request) {
		w.Write(clip)
	})
	origin.HandleFunc("/gone", func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "no such clip", 404)
	})
	base := newLocalServer(t, origin)

	saved := filepath.Join(dir, "saved.mp4")
	expect(t, `
		import std.http;
		import std.http.{Method};
		import std.dict;
		import std.io;`, `
		let base = `+quote(base)+`;
		let clip = `+quote(clipPath)+`;

		// A file as the body: its type by its name, its length told
		println(http.to(Method.Put, base + "/upload").file(clip).timeout(60000).send().expect("an answer").body);
		println(http.to(Method.Post, base + "/upload").header("Content-Type", "video/webm").file(clip).timeout(60000).send().expect("an answer").body);

		// A form, its length told too, for the servers that need it
		let form = http.form().field("title", "Démo").field("empty", "").file("video", clip);
		println(http.to(Method.Post, base + "/form").form(form).timeout(60000).send().expect("an answer").body);

		// Fields, as OAuth2 servers read them
		let fields = dict.empty<String>();
		fields.set("grant type", "a&b");
		fields.set("scope", "read write");
		println(http.to(Method.Post, base + "/fields").fields(fields).send().expect("an answer").body);

		// A download, written whole or not at all; an answer that did not go well is given
		let got = http.download(base + "/clip", `+quote(saved)+`).expect("an answer");
		println(got.status, got.body == "", io.exists(`+quote(saved)+`));
		let gone = http.download(base + "/gone", `+quote(filepath.Join(dir, "gone.mp4"))+`).expect("an answer");
		println(gone.status, gone.body.trim(), io.exists(`+quote(filepath.Join(dir, "gone.mp4"))+`));

		// A file that is not there is no answer
		match http.to(Method.Put, base + "/upload").file(`+quote(filepath.Join(dir, "nope.mp4"))+`).send() {
			case Ok(_): { println("?"); }
			case Err(error): { println(error.kind, error.message.contains("nope.mp4")); }
		}

		// A body set afterwards replaces the file
		println(http.to(Method.Post, base + "/upload").file(clip).body("x").send().expect("an answer").body.split(" ")[1]);
	`,
		fmt.Sprintf("video/mp4 %d PUT %s", len(clip), sum),
		fmt.Sprintf("video/webm %d POST %s", len(clip), sum),
		"Démo||clip.mp4|video/mp4|true|"+sum,
		"application/x-www-form-urlencoded a&b read write",
		"200 true true",
		"404 no such clip false",
		"Other true",
		"1",
	)

	got, err := os.ReadFile(saved)
	if err != nil || !bytes.Equal(got, clip) {
		t.Errorf("the file downloaded is not the one served: %d bytes, %v", len(got), err)
	}
	left, _ := filepath.Glob(filepath.Join(dir, ".*part*"))
	if len(left) != 0 {
		t.Errorf("a partial download was left: %v", left)
	}
}

// The raw forms of the fingerprints are the bytes the hexadecimal ones
// write, and secrets are compared whole.
func TestHashRaw(t *testing.T) {
	expect(t, `
		import std.hash;
		import std.encoding;`, `
		println(encoding.toHex(hash.sha256Raw("abc")) == hash.sha256("abc"), encoding.bytes(hash.sha256Raw("abc")).len());
		println(encoding.toHex(hash.hmacSha256Raw("key", "abc")) == hash.hmacSha256("key", "abc"));
		println(encoding.toBase64(hash.hmacSha256Raw("whsec", "payload")));
		println(hash.equal("a1", "a1"), hash.equal("a1", "a2"), hash.equal("a1", "a12"), hash.equal("", ""));
	`,
		"true 32",
		"true",
		"ygGH5pbmITKM+7qxK+/1j66IXfrJn2F5hUKZcZq8f6U=",
		"true false false true",
	)
}
