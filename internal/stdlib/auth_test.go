package stdlib_test

import (
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/url"
	"sync/atomic"
	"testing"
)

// A call carries what proves who sends it, as each scheme says.
func TestHttpAuthHeaders(t *testing.T) {
	origin := http.NewServeMux()
	origin.HandleFunc("/who", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "%s|%s|%s", r.Header.Get("Authorization"), r.Header.Get("X-Api-Key"), r.URL.Query().Get("key"))
	})
	base := newLocalServer(t, origin)

	expect(t, `
		import std.http;
		import std.http.{Method};`, `
		let who = `+quote(base+"/who")+`;
		println(http.to(Method.Get, who).auth(http.basic("ada", "p:ss")).send().expect("an answer").body);
		println(http.to(Method.Get, who).auth(http.bearer("t0k")).send().expect("an answer").body);
		println(http.to(Method.Get, who).auth(http.apiKey("X-Api-Key", "k1")).send().expect("an answer").body);
		println(http.to(Method.Get, who).auth(http.apiKey("key", "k 2", true)).send().expect("an answer").body);
	`,
		"Basic YWRhOnA6c3M=||",
		"Bearer t0k||",
		"|k1|",
		"||k 2",
	)
}

// The signatures of the examples AWS publishes, so that what S3, R2 and
// the others check is what is sent.
func TestSigV4(t *testing.T) {
	expect(t, `
		import std.http;
		import std.http.{Method};`, `
		// get-vanilla, of the test suite of Signature Version 4
		let suite = http.sigv4("AKIDEXAMPLE", "wJalrXUtnFEMI/K7MDENG+bPxRfiCYEXAMPLEKEY", "us-east-1", "service");
		let vanilla = suite.signAt(http.to(Method.Get, "https://example.amazonaws.com/"), 1440938160000).expect("signed");
		println(vanilla.headers.get("Authorization"));
		println(vanilla.headers.get("X-Amz-Date"));

		// The request of the guide to signing, with a query and a type
		let iam = http.sigv4("AKIDEXAMPLE", "wJalrXUtnFEMI/K7MDENG+bPxRfiCYEXAMPLEKEY", "us-east-1", "iam");
		let listUsers = http.to(Method.Get, "https://iam.amazonaws.com/?Action=ListUsers&Version=2010-05-08")
			.header("Content-Type", "application/x-www-form-urlencoded; charset=utf-8");
		println(iam.signAt(listUsers, 1440938160000).expect("signed").headers.get("Authorization"));

		// The address of S3's guide to presigned URLs
		let s3 = http.sigv4("AKIAIOSFODNN7EXAMPLE", "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY", "us-east-1", "s3");
		println(s3.presignAt(Method.Get, "https://examplebucket.s3.amazonaws.com/test.txt", 86400.seconds(), 1369353600000).expect("an address"));

		// S3 is told the sum of what is sent, or that a file goes unsigned
		let put = s3.signAt(http.to(Method.Put, "https://examplebucket.s3.amazonaws.com/a b.txt").body(""), 1369353600000).expect("signed");
		println(put.headers.get("X-Amz-Content-Sha256"));
		let file = s3.signAt(http.to(Method.Put, "https://examplebucket.s3.amazonaws.com/v.mp4").file("v.mp4"), 1369353600000).expect("signed");
		println(file.headers.get("X-Amz-Content-Sha256"));

		// An address that is not one
		println(s3.signAt(http.to(Method.Get, "::"), 0).reason()?.kind);
	`,
		"AWS4-HMAC-SHA256 Credential=AKIDEXAMPLE/20150830/us-east-1/service/aws4_request, SignedHeaders=host;x-amz-date, Signature=5fa00fa31553b73ebf1942676e86291e8372ff2a2260956d9b8aae1d763fbf31",
		"20150830T123600Z",
		"AWS4-HMAC-SHA256 Credential=AKIDEXAMPLE/20150830/us-east-1/iam/aws4_request, SignedHeaders=content-type;host;x-amz-date, Signature=5d672d79c15b13162d9279b0855cfba6789a8edb4c82c400e06b5924a6f2b5d7",
		"https://examplebucket.s3.amazonaws.com/test.txt?X-Amz-Algorithm=AWS4-HMAC-SHA256&X-Amz-Credential=AKIAIOSFODNN7EXAMPLE%2F20130524%2Fus-east-1%2Fs3%2Faws4_request&X-Amz-Date=20130524T000000Z&X-Amz-Expires=86400&X-Amz-SignedHeaders=host&X-Amz-Signature=aeeed9bbccd4d02ee5c0109b86d86835f995330da4c265957d157751f604d404",
		"e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855",
		"UNSIGNED-PAYLOAD",
		"BadUrl",
	)
}

// An OAuth2 client asks for a token once and keeps it until it runs
// out, proves itself as the server wants, keeps the refresh token the
// server replaces, and says what a server that refuses says.
func TestOAuth2(t *testing.T) {
	var asked atomic.Int32
	origin := http.NewServeMux()
	origin.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		r.ParseForm()
		form := r.PostForm
		// RFC 6749, 2.3.1: both are form-encoded before they are joined
		user, secret, inHeader := r.BasicAuth()
		user, _ = url.QueryUnescape(user)
		secret, _ = url.QueryUnescape(secret)
		w.Header().Set("Content-Type", "application/json")
		switch form.Get("grant_type") {
		case "client_credentials":
			if form.Get("client_id") != "shop" || form.Get("client_secret") != "s3cret" {
				w.WriteHeader(401)
				fmt.Fprint(w, `{"error": "invalid_client", "error_description": "unknown client"}`)
				return
			}
			// expires_in 30: less than the minute a token kept has to have left
			fmt.Fprintf(w, `{"access_token": "cc-%d", "token_type": "bearer", "expires_in": %s, "scope": %q}`,
				asked.Load(), map[bool]string{true: "30", false: "3600"}[form.Get("audience") == "short"], form.Get("scope"))
		case "refresh_token":
			if !inHeader || user != "app" || secret != "a b" {
				w.WriteHeader(401)
				fmt.Fprint(w, `{"error": "invalid_client"}`)
				return
			}
			fmt.Fprintf(w, `{"access_token": "rt-%s", "token_type": "Bearer", "expires_in": 3600, "refresh_token": "%s+"}`,
				form.Get("refresh_token"), form.Get("refresh_token"))
		case "authorization_code":
			sum := sha256.Sum256([]byte(form.Get("code_verifier")))
			if form.Get("code") != "c0de" || form.Get("redirect_uri") != "https://me.example/back" {
				w.WriteHeader(400)
				fmt.Fprint(w, `{"error": "invalid_grant"}`)
				return
			}
			fmt.Fprintf(w, `{"access_token": "ac-%s", "expires_in": 3600, "refresh_token": "r1"}`,
				base64.RawURLEncoding.EncodeToString(sum[:])[:6])
		default:
			w.WriteHeader(400)
			fmt.Fprint(w, `not json at all`)
		}
	})
	origin.HandleFunc("/api", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, r.Header.Get("Authorization"))
	})
	base := newLocalServer(t, origin)

	expect(t, `
		import std.http;
		import std.http.{Method};`, `
		let base = `+quote(base)+`;

		let shop = http.clientCredentials(base + "/token", "shop", "s3cret", ["read", "write"]);
		let first = shop.token().expect("a token");
		println(first.access, first.type, first.scope, first.expiresAt != null, first.refresh, shop.refreshToken());
		println(http.to(Method.Get, base + "/api").auth(shop).send().expect("an answer").body);
		shop.forget();
		println(http.to(Method.Get, base + "/api").auth(shop).send().expect("an answer").body);

		// A token with less than a minute left is not kept
		let short = http.clientCredentials(base + "/token", "shop", "s3cret").with("audience", "short");
		println(short.token().expect("a token").access != short.token().expect("a token").access);

		// The refresh token the server gives replaces the one given
		let person = http.refreshing(base + "/token", "app", "a b", "r0").secretInHeader();
		println(person.token().expect("a token").access, person.refreshToken());
		person.forget();
		println(person.token().expect("a token").access, person.refreshToken());

		// A code brought back by a browser, with the verifier of its challenge
		let pkce = http.pkce();
		let page = http.authorizeUrl(base + "/authorize", "app", "https://me.example/back", ["video.upload"], "st4te", pkce);
		println(page.contains("code_challenge=" + pkce.challenge), page.contains("code_challenge_method=S256"), page.contains("scope=video.upload"));
		let app = http.clientCredentials(base + "/token", "app", "");
		let traded = app.exchangeCode("c0de", "https://me.example/back", pkce.verifier).expect("a token");
		println(traded.access == "ac-" + pkce.challenge[..6], app.refreshToken());

		// What a server that refuses says, with or without JSON
		println(http.clientCredentials(base + "/token", "shop", "wrong").token().reason()?.message);
		println(app.exchangeCode("bad", "https://me.example/back").reason()?.message);
		match http.to(Method.Get, base + "/api").auth(http.clientCredentials(base + "/token", "x", "y")).send() {
			case Ok(_): { println("?"); }
			case Err(error): { println(error.kind, error.url.contains("/token")); }
		}
	`,
		"cc-1 Bearer read write true null null",
		"Bearer cc-1",
		"Bearer cc-2",
		"true",
		"rt-r0 r0+",
		"rt-r0+ r0++",
		"true true true",
		"true r1",
		"no token (status 401): invalid_client: unknown client",
		"no token (status 400): invalid_grant",
		"Other true",
	)
}
