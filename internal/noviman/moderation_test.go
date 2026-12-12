package noviman

import (
	"encoding/base32"
	"fmt"
	"image/png"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"
)

func seededStore(t *testing.T) (*Store, queries) {
	t.Helper()
	s := testStore(t)
	if err := s.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := s.CheckSchema(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := s.SeedDemo(t.Context()); err != nil {
		t.Fatal(err)
	}
	return s, queries{t.Context(), s.DB}
}

func TestWebStaff(t *testing.T) {
	s, q := seededStore(t)
	srv := NewServer(s)
	admin := browser(t, srv, "admin")
	reader := device(t, srv, "reader")
	roles := map[string]*client{}
	for i, role := range []string{"comments", "series", "tickets"} {
		name := fmt.Sprintf("demo_%d", i+1)
		local := NewServer(s)
		phone := device(t, local, name)
		id := num(q.one("SELECT id FROM users WHERE username=$1", name)["id"])
		grant := "/admin/users/" + str(id) + "/staff"
		admin.form(t, grant, url.Values{role: {"on"}}, 422)
		candidate := browser(t, local, name)
		setup := candidate.form(t, "/account/staff-setup", url.Values{"action": {"begin"}, "current_password": {"Noviman-demo-2026!"}}, 200)
		match := regexp.MustCompile(`<code dir="ltr">([A-Z2-7]{32})</code>`).FindStringSubmatch(setup.Body.String())
		if match == nil {
			t.Fatal("enrollment did not render")
		}
		secret, err := base32.StdEncoding.DecodeString(match[1])
		if err != nil {
			t.Fatal(err)
		}
		const qrPath = "/account/staff-setup/qr"
		if !strings.Contains(setup.Body.String(), qrPath) {
			t.Fatal("missing QR in enrollment page")
		}
		qr := candidate.do("GET", qrPath, "", nil)
		status(t, qr, 200)
		if !strings.Contains(qr.Header().Get("Cache-Control"), "no-store") || qr.Header().Get("Content-Type") != "image/png" {
			t.Fatal("unexpected enrollment response headers")
		}
		if _, err := png.Decode(qr.Body); err != nil {
			t.Fatal("invalid enrollment PNG")
		}
		other := browser(t, local, name)
		other.get(t, qrPath, 404)
		// Replay the enrollment code, then supply a fresh code from the next slot.
		step := time.Now().Unix() / 30
		candidate.form(t, "/account/staff-setup", url.Values{"action": {"confirm"}, "code": {totp(secret, step)}}, 303)
		candidate.get(t, qrPath, 404)
		admin.form(t, grant, url.Values{role: {"on"}}, 303)
		phone.api(t, "GET", "account", nil, 401)
		guest := client{server: local}
		guest.api(t, "POST", "session", Row{"login": name, "password": "Noviman-demo-2026!"}, 403)
		guest.get(t, "/login", 200)
		credentials := url.Values{"login": {name}, "password": {"Noviman-demo-2026!"}}
		guest.form(t, "/login", credentials, 401)
		credentials.Set("code", totp(secret, step))
		guest.form(t, "/login", credentials, 401)
		credentials.Set("code", totp(secret, step+1))
		guest.form(t, "/login", credentials, 303)
		guest.get(t, "/account", 200)
		guest.get(t, "/admin/users", 403)
		guest.get(t, "/admin", 403)
		guest.form(t, "/admin/users/1/credits", url.Values{}, 403)
		guest.get(t, "/workspace", 403)
		page := guest.get(t, "/novels/city-of-last-stars/chapter/4?group=1", 200)
		if !strings.Contains(page, `id="prose"`) || strings.Contains(page, `id="discussion"`) {
			t.Fatal("paid preview or deferred discussion failed")
		}
		if !strings.Contains(guest.get(t, "/novels/city-of-last-stars/chapter/4?group=1&comments_page=1", 200), `id="discussion"`) {
			t.Fatal("staff discussion missing")
		}
		if q.find("SELECT 1 FROM wallet_entries WHERE user_id=$1 UNION ALL SELECT 1 FROM entitlements WHERE user_id=$1 UNION ALL SELECT 1 FROM read_visits WHERE user_id=$1", id) != nil {
			t.Fatal("staff access created a transaction or visit")
		}
		if q.find("SELECT 1 FROM audit_logs WHERE user_id=$1 AND action='staff.read'", id) == nil {
			t.Fatal("review not audited")
		}
		guest.form(t, "/admin/series/1/purge", url.Values{}, 403)
		roles[role] = &guest
	}
	comments, series, support := roles["comments"], roles["series"], roles["tickets"]
	support.get(t, "/staff/series", 403)
	support.get(t, "/staff/comments", 403)
	comments.get(t, "/staff/series", 403)
	series.get(t, "/staff/comments", 403)
	comments.get(t, "/tickets/NV-DEMO000001", 404)
	support.get(t, "/tickets/NV-DEMO000001", 200)
	support.form(t, "/tickets/NV-DEMO000001/reply", url.Values{"body": {"Resolved"}, "status": {"closed"}}, 303)
	if reader.api(t, "GET", "tickets/1", nil, 200)["ticket"].(map[string]any)["status"] != "بسته" {
		t.Fatal("support reply not visible")
	}
	reader.api(t, "POST", "comments/1/report", Row{"reason": "comment-only"}, 204)
	reader.api(t, "POST", "novels/1/report", Row{"reason": "first"}, 204)
	reader.api(t, "POST", "novels/1/report", Row{"reason": "series-only"}, 204)
	if num(q.one("SELECT count(*) AS n FROM reports")["n"]) != 2 {
		t.Fatal("reports were duplicated")
	}
	only := comments.get(t, "/staff/comments", 200)
	if !strings.Contains(only, "comment-only") || strings.Contains(only, "series-only") {
		t.Fatal("wrong queue")
	}
	comments.form(t, "/admin/reports/2", url.Values{"action": {"hide"}}, 404)
	comments.form(t, "/admin/reports/1", url.Values{"action": {"hide"}}, 303)
	reader.api(t, "GET", "comments/1/replies", nil, 404)
	comments.get(t, "/staff/comments?state=hidden", 200)
	comments.form(t, "/staff/comments/1", url.Values{"action": {"restore"}}, 303)
	reader.api(t, "GET", "comments/1/replies", nil, 200)
	series.get(t, "/staff/series?state=reported", 200)
	if !strings.Contains(series.get(t, "/staff/series/1", 200), "series-only") {
		t.Fatal("missing series report")
	}
	series.form(t, "/admin/novels", url.Values{"title": {"Moderation"}, "author": {"Author"}, "slug": {"moderation"}, "synopsis": {"Description"}, "format": {"comic"}, "status": {"ongoing"}, "genres[]": {"1"}, "cover": {"1"}}, 303)
	series.form(t, "/staff/series-reports/1", url.Values{}, 404)
	const path = "/staff/series/1/visibility"
	transition := func(who *client, action string, v int, code int) {
		who.form(t, path, url.Values{"version": {str(v)}, "reason": {"investigation"}, "action": {action}, "confirm": {"city-of-last-stars"}}, code)
	}
	transition(support, "suspend", 0, 403)
	transition(series, "delete", 0, 409)
	transition(series, "suspend", 0, 303)
	transition(series, "activate", 0, 409)
	paid := str(q.one("SELECT translation_id FROM entitlements LIMIT 1")["translation_id"])
	for _, target := range []string{"novels/1", "novels/1/groups", "novels/1/chapters", "novels/1/discussion", "comments/1/replies", "translations/" + paid + "/content", "translations/" + paid + "/unlock"} {
		reader.api(t, "GET", target, nil, 404)
	}
	reader.api(t, "POST", "translations/"+paid+"/unlock", Row{"operation": "a6ac40aa-427e-4170-99c6-d20641c9fff6", "price": 10, "automatic": false}, 404)
	series.get(t, "/staff/series/1?tab=chapters", 200)
	series.get(t, "/staff/translations/"+paid, 200)
	support.get(t, "/staff/translations/"+paid, 403)
	series.form(t, "/staff/series-reports/2", url.Values{}, 303)
	transition(series, "activate", 1, 303)
	reader.api(t, "GET", "translations/"+paid+"/content", nil, 200)
	transition(series, "suspend", 2, 303)
	transition(series, "delete", 3, 303)
	series.get(t, "/staff/translations/"+paid, 404)
	transition(series, "restore", 4, 403)
	transition(admin, "restore", 4, 303)
	reader.api(t, "GET", "novels/1", nil, 404)
	transition(admin, "activate", 5, 303)
	reader.api(t, "GET", "translations/"+paid+"/content", nil, 200)
	admin.form(t, "/admin/users/4/staff", url.Values{}, 303)
	comments.get(t, "/staff/comments", 303)
}

func TestNotificationBatches(t *testing.T) {
	s, q := seededStore(t)
	q.exec("INSERT INTO users(name,username,email,password) SELECT 'name','bulk'||i,'bulk'||i||'@example.test',$1 FROM generate_series(1,512) i", passwordHash(token()+"A7!x"))
	q.exec("INSERT INTO follows(user_id,group_id) SELECT id,1 FROM users WHERE username LIKE 'bulk%'")
	q.exec("INSERT INTO reader_settings(user_id,group_alerts) SELECT id,false FROM users WHERE username='bulk1'")
	n := num(q.one("SELECT count(*) AS n FROM follows WHERE group_id=1")["n"]) - 1
	queue := func(q queries) {
		enqueue(q, "group_post", nil, 1, nil, "batch-test", Row{"kind": "group_post", "title": "check"})
	}
	if err := func() (err error) {
		defer commandError(&err)
		s.transaction(t.Context(), func(tx queries) { queue(tx); panic(failure{409, "abort"}) })
		return
	}(); err == nil || q.find("SELECT id FROM notification_jobs") != nil {
		t.Fatal("rollback left a pending delivery")
	}
	queue(q)
	for _, expected := range []int64{250, 500, n, n} {
		if err := s.DeliverNotifications(t.Context(), 1); err != nil {
			t.Fatal(err)
		}
		if count := num(q.one("SELECT count(*) AS n FROM notifications WHERE event_key='batch-test'")["n"]); count != expected {
			t.Fatalf("want %d notifications, got %d", expected, count)
		}
	}
	queue(q)
	if err := s.DeliverNotifications(t.Context(), 4); err != nil {
		t.Fatal(err)
	}
	if q.find("SELECT id FROM notification_jobs") != nil || num(q.one("SELECT count(*) AS n FROM notifications WHERE event_key='batch-test'")["n"]) != n {
		t.Fatal("retry duplicated recipients or left the job pending")
	}
}

func TestAssetCacheBoundary(t *testing.T) {
	srv := NewServer(&Store{})
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/assets/site.css", nil)
	srv.ServeHTTP(rec, req)
	status(t, rec, 200)
	tag := rec.Header().Get("ETag")
	if tag == "" || !strings.HasPrefix(rec.Header().Get("Cache-Control"), "public") || len(rec.Result().Cookies()) > 0 {
		t.Fatal("unexpected asset policy")
	}
	req.Header.Set("If-None-Match", tag)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	status(t, rec, 304)
}

func TestAuthenticatorVector(t *testing.T) {
	// RFC 6238 SHA-1 vector at 59 seconds, truncated to six digits.
	if totp([]byte("12345678901234567890"), 1) != "287082" {
		t.Fatal("invalid authenticator code")
	}
}

func TestRankingOrder(t *testing.T) {
	s, q := seededStore(t)
	guest := client{server: NewServer(s)}
	// Include several completions and purchases by one account on one series.
	q.exec("INSERT INTO reading_progress(user_id,translation_id,percent,completed_at) SELECT 1,t.id,100,now() FROM translations t JOIN chapters ch ON ch.id=t.chapter_id WHERE ch.novel_id=2 ON CONFLICT DO NOTHING")
	q.exec("INSERT INTO entitlements(user_id,translation_id,source) SELECT 1,t.id,'test' FROM translations t JOIN chapters ch ON ch.id=t.chapter_id WHERE ch.novel_id=2 ON CONFLICT DO NOTHING")
	q.exec("INSERT INTO ratings(user_id,novel_id,score) VALUES(1,1,5),(1,2,9) ON CONFLICT(user_id,novel_id) DO UPDATE SET score=excluded.score")
	q.exec("UPDATE novels SET visibility='suspended' WHERE id=3")
	reference := map[string]string{
		"rankings?sort=readers": "SELECT count(DISTINCT user_id) FROM reading_progress p JOIN translations t ON t.id=p.translation_id JOIN chapters ch ON ch.id=t.chapter_id WHERE ch.novel_id=n.id AND p.completed_at IS NOT NULL",
		"rankings?sort=buyers":  "SELECT count(DISTINCT user_id) FROM entitlements e JOIN translations t ON t.id=e.translation_id JOIN chapters ch ON ch.id=t.chapter_id WHERE ch.novel_id=n.id",
		"novels?sort=popular":   "SELECT count(*) FROM bookmarks WHERE novel_id=n.id AND active",
		"novels?sort=rating":    "SELECT (COALESCE(sum(score),0)+140.0)/(count(*)+20) FROM ratings WHERE novel_id=n.id",
	}
	for route, score := range reference {
		want := q.rows("SELECT n.id FROM published_novels n ORDER BY (" + score + ") DESC,n.id")
		got := guest.api(t, "GET", route, nil, 200)["data"].([]any)
		limit := 24
		if strings.HasPrefix(route, "rankings") {
			limit = 20
		}
		if len(got) != min(limit, len(want)) {
			t.Fatalf("unexpected length for %s", route)
		}
		for i, row := range got {
			if num(row.(map[string]any)["id"]) != num(want[i]["id"]) {
				t.Fatalf("%s incorrect rank %d", route, i+1)
			}
		}
	}
}
