package noviman

import (
	"net/url"
	"reflect"
	"testing"
)

func TestReaderSessionsAndCatalog(t *testing.T) {
	s := testStore(t)
	if err := s.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := s.SeedDemo(t.Context()); err != nil {
		t.Fatal(err)
	}
	srv := NewServer(s)
	guest := &client{server: srv}
	for _, p := range []string{"/", "/rankings", "/browse?min=۱۲", "/pages/faq"} {
		guest.get(t, p, 200)
		if guest.cookie != nil || guest.csrf != "" {
			t.Fatalf("unnecessary guest session on %s", p)
		}
	}
	get := func(p string) Row { return guest.api(t, "GET", p, nil, 200) }
	if !reflect.DeepEqual(get("novels?min=12"), get("novels?min=۱٢")) ||
		!reflect.DeepEqual(get("novels/1/chapters?number=2"), get("novels/1/chapters?number=۲")) {
		t.Fatal("localized digits changed results")
	}
	guest.api(t, "GET", "novels?min=۱x", nil, 422)
	guest.get(t, "/novels/city-of-last-stars/jump?number=۱", 303)
	guest.get(t, "/login", 200)
	if guest.cookie == nil || guest.csrf == "" {
		t.Fatal("missing login CSRF token")
	}
	first := &client{server: srv}
	const pass = "Noviman-demo-2026!"
	login := first.api(t, "POST", "session", Row{"login": "reader", "password": pass}, 200)
	first.token = str(login["token"])
	second := device(t, srv, "reader")
	other := browser(t, srv, "translator")
	web := browser(t, srv, "reader")
	key := str(login["account_key"])
	if len(key) != 36 || second.api(t, "GET", "account", nil, 200)["account_key"] != key {
		t.Fatal("account key missing or unstable")
	}
	first.api(t, "PUT", "account", Row{"action": "revoke_others", "current_password": "wrong"}, 403)
	second.api(t, "GET", "account", nil, 200)
	web.get(t, "/account", 200)
	first.api(t, "PUT", "account", Row{"action": "revoke_others", "current_password": pass}, 204)
	second.api(t, "GET", "account", nil, 401)
	web.get(t, "/account", 303)
	first.api(t, "GET", "account", nil, 200)
	other.get(t, "/account", 200)
	web = browser(t, srv, "reader")
	web.get(t, "/account", 200)
	w := web.form(t, "/account", url.Values{"action": {"revoke_others"}, "current_password": {pass}}, 303)
	if w.Header().Get("Location") != "/account?revoked=1" {
		t.Fatal("missing revoke confirmation")
	}
	first.api(t, "GET", "account", nil, 401)
	web.get(t, "/account", 200)
	web.form(t, "/logout", nil, 303)
	if web.cookie == nil || web.cookie.MaxAge >= 0 {
		t.Fatal("browser session not cleared")
	}
}
