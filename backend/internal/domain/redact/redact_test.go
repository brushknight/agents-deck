package redact

import (
	"encoding/base64"
	"strings"
	"testing"
)

// basic is a made-up "user:password" in base64, as after "Basic".
func basic() string { return base64.StdEncoding.EncodeToString([]byte("someone:" + fake("", 16))) }

// fake builds a made-up secret: prefix plus n characters of a fixed
// mixed-case pattern. The secrets are assembled at run time so no
// key-shaped string sits in the source (and no secret scanner trips on it).
// None of them is, or was, a real key.
func fake(prefix string, n int) string {
	const pat = "Q7mZp2Xk9RtB4wNc6YhLd3Vf8GsJ1aUe5"
	var b strings.Builder
	b.WriteString(prefix)
	for i := 0; i < n; i++ {
		b.WriteByte(pat[(i*7+3)%len(pat)])
	}
	return b.String()
}

func TestStringRedacts(t *testing.T) {
	cases := []struct {
		name, in, want string
	}{
		{"anthropic", "use " + fake("sk-"+"ant-api03-", 40) + " for it", "use [redacted:anthropic] for it"},
		{"openai", "key " + fake("sk-"+"proj-", 40), "key [redacted:openai]"},
		{"github classic", fake("gh"+"p_", 36), "[redacted:github]"},
		{"github fine-grained", fake("github"+"_pat_", 60), "[redacted:github]"},
		{"slack", "bot " + fake("xo"+"xb-", 30), "bot [redacted:slack]"},
		{"aws", "id " + "AK" + "IA" + strings.ToUpper(fake("", 16)) + " ok", "id [redacted:aws] ok"},
		{"google", fake("AI"+"za", 35), "[redacted:google]"},
		{"stripe", fake("sk"+"_live_", 24), "[redacted:stripe]"},
		{"paddle", "new token " + fake("pdl"+"_live_apikey_", 30), "new token [redacted:paddle]"},
		{"agents deck", fake("ad"+"k_", 32), "[redacted:agents-deck]"},
		{"jwt", fake("ey"+"J", 20) + "." + fake("ey"+"J", 30) + "." + fake("", 24), "[redacted:jwt]"},
		{"bearer", `curl -H "Authorization: Bearer ` + fake("", 20) + `"`, `curl -H "Authorization: Bearer [redacted:bearer]"`},
		{"url password", "git clone https://bot:" + fake("", 12) + "@git.example.com/r.git", "git clone https://bot:[redacted:password]@git.example.com/r.git"},
		{"name equals", "export API_KEY=" + fake("", 20), "export API_KEY=[redacted:secret]"},
		{"name colon quoted", `password: "hunter2-but-longer"`, `password: "[redacted:secret]"`},
		{"json", `{"client_secret":"` + fake("", 18) + `"}`, `{"client_secret":"[redacted:secret]"}`},
		{"private key", "-----BEGIN RSA PRIVATE KEY-----\nMIIEow\n-----END RSA PRIVATE KEY----- done", "[redacted:private-key] done"},
		{"private key cut off", "here: -----BEGIN OPENSSH PRIVATE KEY-----\nb3Blbn", "here: [redacted:private-key]"},
		{"random", "it is " + fake("", 40) + " now", "it is [redacted:token] now"},
		{"named kind wins", "GITHUB_TOKEN=" + fake("gh"+"p_", 36), "GITHUB_TOKEN=[redacted:github]"},
		{"two in one", fake("gh"+"p_", 36) + " and " + fake("sk"+"_test_", 20), "[redacted:github] and [redacted:stripe]"},

		{"pgp", "-----BEGIN PGP " + "PRIVATE KEY BLOCK-----\n\n" + fake("", 64) + "/" + fake("", 20) + "\n=" + fake("", 4) + "\n-----END PGP " + "PRIVATE KEY BLOCK----- ok", "[redacted:private-key] ok"},
		{"pgp, no end", "key: -----BEGIN PGP " + "PRIVATE KEY BLOCK-----\n" + fake("", 64) + "/" + fake("", 9) + "\nmore", "key: [redacted:private-key]"},
		{"pgp, crlf", "-----BEGIN PGP " + "PRIVATE KEY BLOCK-----\r\n\r\n" + fake("", 40) + "\r\n-----END PGP " + "PRIVATE KEY BLOCK-----\r\nok", "[redacted:private-key]\r\nok"},
		{"lower-case pem", "-----begin rsa " + "private key-----\nMIIEow" + fake("", 30) + "\n-----end rsa " + "private key-----\nok", "[redacted:private-key]\nok"},
		{"mixed-case pem, no end", "-----Begin " + "Private Key-----\n" + fake("", 30), "[redacted:private-key]"},
		{"mixed-case begin, upper end", "-----begin openssh " + "private key-----\n" + fake("", 30) + "\n-----END OPENSSH " + "PRIVATE KEY----- ok", "[redacted:private-key] ok"},
		{"basic header", `curl -H "Authorization: Basic ` + basic() + `"`, `curl -H "Authorization: Basic [redacted:basic-auth]"`},
		{"basic header, lower case", "authorization: basic " + basic(), "authorization: basic [redacted:basic-auth]"},
		{"basic header, not base64", "Authorization: Basic " + fake("", 8) + "-" + fake("", 8), "Authorization: Basic [redacted:basic-auth]"},
		{"basic header, json", `{"Authorization": "Basic ` + basic() + `"}`, `{"Authorization": "Basic [redacted:basic-auth]"}`},
		{"proxy basic header", "Proxy-Authorization: Basic " + basic(), "Proxy-Authorization: Basic [redacted:basic-auth]"},
		{"basic alone", "send Basic " + basic() + " to it", "send Basic [redacted:basic-auth] to it"},
		{"basic alone, no padding", "BASIC " + strings.TrimRight(base64.StdEncoding.EncodeToString([]byte("ab:"+fake("", 7))), "="), "BASIC [redacted:basic-auth]"},
		{"basic, shortest", "Basic " + base64.StdEncoding.EncodeToString([]byte("ab:c")) + ".", "Basic [redacted:basic-auth]."},
		{"basic, one character over", "Basic " + base64.StdEncoding.EncodeToString([]byte("someone:"+fake("", 16))) + "Q", "Basic [redacted:basic-auth]"},
		{"basic inside a basic value", "Basic " + base64.StdEncoding.EncodeToString([]byte("someone:"+fake("", 16))) + "+basic " + basic(), "Basic [redacted:basic-auth] [redacted:basic-auth]"},
		{"basic twice", "Basic Basic " + basic(), "Basic Basic [redacted:basic-auth]"},
		{"basic, empty user", "curl -u sent Basic " + base64.StdEncoding.EncodeToString([]byte(":"+fake("", 12))), "curl -u sent Basic [redacted:basic-auth]"},
		{"basic, empty user, 8 characters", "Basic " + base64.StdEncoding.EncodeToString([]byte(":"+fake("", 8))), "Basic [redacted:basic-auth]"},
		{"basic, slash in the user", "Basic " + base64.StdEncoding.EncodeToString([]byte("ci?0bot:"+fake("", 10))), "Basic [redacted:basic-auth]"},
		{"basic with a colon", "Basic: " + basic() + " and basic:" + basic(), "Basic: [redacted:basic-auth] and basic:[redacted:basic-auth]"},
		{"basic header, short value", "Authorization: Basic " + base64.RawStdEncoding.EncodeToString([]byte("a:bc")), "Authorization: Basic [redacted:basic-auth]"},
		{"basic, new line", "Basic\r\n" + basic(), "Basic\r\n[redacted:basic-auth]"},
		{"arrow", "password => '" + fake("", 14) + "'", "password => '[redacted:secret]'"},
		{"arrow, quoted name", `"password" => "` + fake("", 14) + `",`, `"password" => "[redacted:secret]",`},
		{"arrow, no spaces", "'api_key'=>'" + fake("", 14) + "'", "'api_key'=>'[redacted:secret]'"},
		{"arrow, ruby symbol", ":client_secret => ENV_" + fake("", 10), ":client_secret => [redacted:secret]"},
		{"arrow, no quotes", "token=>" + fake("", 14), "token=>[redacted:secret]"},
		{"arrow, across lines", "token =>\n  " + fake("", 14), "token =>\n  [redacted:secret]"},
	}
	for _, c := range cases {
		if got := String(c.in); got != c.want {
			t.Errorf("%s:\n got  %q\n want %q", c.name, got, c.want)
		}
	}
}

func TestStringKeepsOrdinaryText(t *testing.T) {
	for _, s := range []string{
		"",
		"fix the login bug and run the tests",
		"rename max_tokens to maxTokens in config.go",
		"tokens: 120000 used today",
		"Bearer authentication is described in docs/protocol.md",
		"the task-runner-for-the-nightly-build is slow",
		"look at commit 179515df6857650a44c78dba114bb8587a73bfc3",
		"agent 857bfa4b-3232-40c4-8230-3c8505bf7d72 is done",
		"open backend/internal/infrastructure/httpserver/server/queue_test.go and clients/flutter/agents_ui/lib/src/agents_app.dart",
		"the function TestStringKeepsOrdinaryTextWhenItIsLong passes",
		"sha256 e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855",
		"https://github.com/example/repo/pull/90",
		"password reset email copy: keep it short",
		"Already [redacted:github] here",
		"Basic auth is described in the README",
		"Basic setup: install, then pair a board",
		"BASIC was my first language",
		"Authorization: Basic realm is set by the server",
		"Authorization: Basic Rea…",
		"the Authorization: Basic header carries a user and a password",
		"WWW-Authenticate: Basic realm=\"deck\"",
		"basic usage of the CLI is in docs",
		"Basic Okay, Basic Ezra and Basic Protozoa",
		"the Paleozoic era: Basic Lorenzo",
		"Authorization: Basic.",
		"send Authorization: Basic + a token, or Bearer",
		"Basic ozone and basic azote",
		"Basic: install, then pair",
		"Basic " + base64.StdEncoding.EncodeToString([]byte(":short")) + " is too short with no user",
		"Basic " + base64.StdEncoding.EncodeToString([]byte("\x01b:"+fake("", 10))) + " is not text",
		"Basic " + base64.StdEncoding.EncodeToString([]byte(":\x01"+fake("", 10))) + " is not text either",
		"token=>[redac…",
		"items.map { |x| x => x * 2 }",
		"$a = ['name' => 'deck', 'count' => 3];",
		"tokens => 120000",
		"keep the PRIVATE KEY in the vault",
		"BEGIN PRIVATE KEY is how the file starts",
		"-----BEGIN PUBLIC KEY-----",
		"-----BEGIN PGP PUBLIC KEY BLOCK-----",
		"-----BEGIN PGP SIGNATURE-----",
		"-----BEGIN CERTIFICATE-----",
		"----- begin private key -----",
		"the private key block goes in a file",
	} {
		if got := String(s); got != s {
			t.Errorf("changed ordinary text:\n in  %q\n out %q", s, got)
		}
	}
}

func TestStringIsIdempotent(t *testing.T) {
	in := "token=" + fake("", 20) + " and " + fake("gh"+"p_", 36) + " and Bearer " + fake("", 20) +
		" and Authorization: Basic " + basic() + " and Basic " + basic() + " and password => " + fake("", 12) +
		" and token=>" + fake("", 12) + " and -----begin pgp " + "private key block-----\n" + fake("", 40)
	once := String(in)
	if twice := String(once); twice != once {
		t.Errorf("second pass changed it:\n once  %q\n twice %q", once, twice)
	}
}
