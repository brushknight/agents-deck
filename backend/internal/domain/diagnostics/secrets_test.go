package diagnostics

import (
	"strings"
	"testing"
)

// made-up key material, built at run time so no file holds a key-shaped string.
func fake(prefix string, n int) string {
	const pat = "Q7mZp2Xk9RtB4wNc6YhLd3Vf8GsJ1aUe5"
	var b strings.Builder
	b.WriteString(prefix)
	for i := 0; i < n; i++ {
		b.WriteByte(pat[(i*7+3)%len(pat)])
	}
	return b.String()
}

func TestSecrets(t *testing.T) {
	body := fake("", 64)
	for _, c := range []struct{ name, in, want string }{
		{"known shape", "use " + fake("adk"+"_", 24) + " here", "use [redacted:agents-deck] here"},
		{"key block", "a\n-----BEGIN RSA PRIVATE KEY-----\n" + body + "\n-----END RSA PRIVATE KEY-----\nb", "a\n[redacted:private-key]\nb"},
		{"key block, no END", "a\n-----BEGIN OPENSSH PRIVATE KEY-----\n" + body + "\nb", "a\n[redacted:private-key]"},
		{"key block, BEGIN cut off", body + "\n" + body + "/x+y\n-----END RSA PRIVATE KEY-----\nb", "[redacted:private-key]\nb"},
		{"cut off, then a whole one", body + "\n-----END EC PRIVATE KEY-----\nb\n-----BEGIN EC PRIVATE KEY-----\n" + body + "\n-----END EC PRIVATE KEY-----\nc",
			"[redacted:private-key]\nb\n[redacted:private-key]\nc"},
		{"pgp block", "a\n-----BEGIN PGP " + "PRIVATE KEY BLOCK-----\n\n" + body + "\n=" + body[:4] + "\n-----END PGP " + "PRIVATE KEY BLOCK-----\nb", "a\n[redacted:private-key]\nb"},
		{"pgp block, BEGIN cut off", body + "/x\n=" + body[:4] + "\n-----END PGP " + "PRIVATE KEY BLOCK-----\nb", "[redacted:private-key]\nb"},
		{"lower-case block, BEGIN cut off", body + "\r\n-----end rsa " + "private key-----\r\nb", "[redacted:private-key]\r\nb"},
		{"basic auth", "GET / Authorization: Basic " + body[:20] + "==", "GET / Authorization: Basic [redacted:basic-auth]"},
		{"arrow password", "conf: 'password' => '" + body[:12] + "'", "conf: 'password' => '[redacted:secret]'"},
		{"public key END is not a key", "x\n-----END PGP PUBLIC KEY BLOCK-----\ny", "x\n-----END PGP PUBLIC KEY BLOCK-----\ny"},
		{"nothing", "GET /admin/v1/system 200 in 3 ms", "GET /admin/v1/system 200 in 3 ms"},
	} {
		if got := Secrets(c.in); got != c.want {
			t.Errorf("%s:\n got %q\nwant %q", c.name, got, c.want)
		}
	}
}
