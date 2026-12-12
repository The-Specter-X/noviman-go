package noviman

import (
	"net/url"
	"strings"
	"testing"
)

func TestCredentialPolicy(t *testing.T) {
	const strong = "A1234567!z"
	for _, pass := range []string{strong, strings.Repeat("a", 118) + strong} {
		if !validNewPassword(pass) {
			t.Fatal("rejected valid password")
		}
	}
	for _, pass := range []string{"A123456!z", "aaaaaaa1!z", "ABCDEFGH!9", "Abcdefgh!z", "Abcdefgh1z", strong + " ", strong + "۹", strong + "\n", strings.Repeat("Z", 119) + strong} {
		if validNewPassword(pass) {
			t.Fatal("weak or non-ASCII password accepted")
		}
	}
	long := strings.Repeat("A", 72) + strong
	h := passwordHash(long)
	if !matches(h, long) || matches(h, long+"A") || matches(h, long[:72]) || h == passwordHash(long) {
		t.Fatal("hash truncation or salt reuse")
	}
	uri, err := url.Parse(enrollmentURI("reader_2", "EXAMPLE"))
	if err != nil || uri.Scheme != "otpauth" || uri.Host != "totp" || uri.Path != "/Noviman:reader_2" ||
		uri.Query().Get("secret") != "EXAMPLE" || uri.Query().Get("issuer") != "Noviman" ||
		uri.Query().Get("algorithm") != "SHA1" || uri.Query().Get("digits") != "6" || uri.Query().Get("period") != "30" {
		t.Fatal("unexpected TOTP URI")
	}
}

func TestPolicyAcrossAccountRoutes(t *testing.T) {
	s, _ := seededStore(t)
	srv := NewServer(s)
	guest := client{server: srv}
	for _, name := range []string{"Kate", " user", "کاربر", "reader_2"} {
		pass := "A1234567!z"
		if name == "reader_2" {
			pass = "noUppercase"
		}
		guest.api(t, "POST", "register", Row{"username": name, "email": "policy@example.test", "password": pass, "password_confirmation": pass}, 422)
	}
	const weak = "1234567890"
	guest.api(t, "POST", "session", Row{"login": "reader", "password": weak}, 401)
	if matches(passwordHash("Someth1ng!"), weak) {
		t.Fatal("weak credential accepted")
	}
	for _, name := range []string{"admin", "reader"} {
		browser(t, srv, name).form(t, "/account", url.Values{"action": {"password"}, "current_password": {"Noviman-demo-2026!"}, "password": {weak}, "password_confirmation": {weak}}, 422)
	}
}
