package noviman

import (
	"bytes"
	"context"
	"encoding/base32"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

type client struct {
	server *Server
	token  string
	cookie *http.Cookie
	csrf   string
}

func (cl *client) do(method, path, kind string, body io.Reader) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, body)
	if kind != "" {
		r.Header.Set("Content-Type", kind)
	}
	if cl.token != "" {
		r.Header.Set("Authorization", "Bearer "+cl.token)
	}
	if cl.cookie != nil {
		r.AddCookie(cl.cookie)
	}
	if cl.csrf != "" {
		r.Header.Set("X-CSRF-TOKEN", cl.csrf)
	}
	w := httptest.NewRecorder()
	cl.server.ServeHTTP(w, r)
	for _, ck := range w.Result().Cookies() {
		if ck.Name == "noviman_session" {
			cl.cookie = ck
		}
	}
	return w
}
func status(t *testing.T, w *httptest.ResponseRecorder, code int) {
	t.Helper()
	if w.Code != code {
		t.Fatalf("expected HTTP %d, received %d: %.400s", code, w.Code, w.Body.String())
	}
}
func (cl *client) api(t *testing.T, method, path string, v Row, code int) Row {
	t.Helper()
	var b io.Reader
	if v != nil {
		b = strings.NewReader(jsonString(v))
	}
	w := cl.do(method, "/api/v1/"+path, "application/json", b)
	if w.Code != code {
		t.Fatalf("%s %s: expected HTTP %d, received %d: %.400s", method, path, code, w.Code, w.Body.String())
	}
	if !strings.Contains(w.Header().Get("Cache-Control"), "no-store") {
		t.Fatal("missing no-store")
	}
	if w.Body.Len() == 0 {
		return nil
	}
	var out Row
	d := json.NewDecoder(w.Body)
	d.UseNumber()
	if e := d.Decode(&out); e != nil {
		t.Fatal(e)
	}
	return out
}
func (cl *client) get(t *testing.T, path string, code int) string {
	t.Helper()
	w := cl.do("GET", path, "", nil)
	status(t, w, code)
	body := w.Body.String()
	if m := regexp.MustCompile("name=\"csrf-token\" content=\"([^\"]+)\"").FindStringSubmatch(body); len(m) > 1 {
		cl.csrf = m[1]
	}
	return body
}
func (cl *client) form(t *testing.T, path string, data url.Values, code int) *httptest.ResponseRecorder {
	t.Helper()
	w := cl.do("POST", path, "application/x-www-form-urlencoded", strings.NewReader(data.Encode()))
	status(t, w, code)
	return w
}
func device(t *testing.T, s *Server, name string) *client {
	t.Helper()
	c := &client{server: s}
	r := c.api(t, "POST", "session", Row{"login": name, "password": "Noviman-demo-2026!"}, 200)
	c.token = str(r["token"])
	return c
}
func browser(t *testing.T, s *Server, name string) *client {
	t.Helper()
	c := &client{server: s}
	c.get(t, "/login", 200)
	data := url.Values{"login": {name}, "password": {"Noviman-demo-2026!"}}
	if name == "admin" {
		seed, err := s.RotateStaffKey(t.Context(), name)
		if err != nil {
			t.Fatal(err)
		}
		secret, err := base32.StdEncoding.DecodeString(seed)
		if err != nil {
			t.Fatal(err)
		}
		data.Set("code", totp(secret, time.Now().Unix()/30))
	}
	c.form(t, "/login", data, 303)
	c.get(t, "/account", 200)
	return c
}
func testStore(t *testing.T) *Store {
	t.Helper()
	dsn := os.Getenv("NOVIMAN_TEST_DSN")
	if dsn == "" {
		t.Skip("set NOVIMAN_TEST_DSN to a disposable PostgreSQL database")
	}
	u, err := url.Parse(dsn)
	if err != nil || (u.Scheme != "postgresql" && u.Scheme != "postgres") {
		t.Fatal("NOVIMAN_TEST_DSN must be a PostgreSQL URL")
	}
	cfg := Config{MFAKey: make([]byte, 32), DSN: dsn, DataDir: t.TempDir(), Origin: "http://127.0.0.1:8000"}
	admin, err := Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { admin.DB.Close() })
	schema := "test_" + token()[:20]
	if _, err = admin.DB.Exec("CREATE SCHEMA " + schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := admin.DB.Exec("DROP SCHEMA " + schema + " CASCADE"); err != nil {
			t.Error(err)
		}
	})
	params := u.Query()
	params.Set("search_path", schema+",public")
	u.RawQuery = params.Encode()
	cfg.DSN = u.String()
	s, err := Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.DB.Close() })
	return s
}

func TestPlatform(t *testing.T) {
	s := testStore(t)
	var e error
	ctx := context.Background()
	if e = s.Migrate(ctx); e != nil {
		t.Fatal(e)
	}
	if e = s.Migrate(ctx); e != nil {
		t.Fatal(e)
	}
	if e = s.SeedDemo(ctx); e != nil {
		t.Fatal(e)
	}
	if e = s.SeedDemo(ctx); e == nil {
		t.Fatal("second demo seed succeeded")
	}
	srv := NewServer(s)
	q := queries{ctx, s.DB}
	slug := "/novels/city-of-last-stars"
	guest := &client{server: srv}
	reader := device(t, srv, "reader")
	other := device(t, srv, "translator")
	one := func(sql string, args ...any) int64 { return num(q.one(sql, args...)["id"]) }
	free := one("SELECT t.id" + variants + " AND n.slug='city-of-last-stars' AND ch.number=2 ORDER BY t.id LIMIT 1")
	paid := one("SELECT translation_id AS id FROM entitlements LIMIT 1")
	locked := one("SELECT t.id"+variants+" AND ch.number=4 AND n.slug='city-of-last-stars' AND t.id<>$1 LIMIT 1", paid)
	t.Run("public pages and catalog types", func(t *testing.T) {
		for _, p := range []string{"/", "/?page=2", "/browse?sort=rating", "/rankings?sort=buyers", "/rankings?type=groups", "/translators/mahnevis", slug, slug + "/chapter/1", "/store", "/register", "/forgot-password", "/pages/faq", "/comments/1"} {
			guest.get(t, p, 200)
		}
		for _, p := range []string{"releases", "rankings?sort=readers", "novels?q=شهر", "filters", "groups", "groups/1", "novels/1/chapters?after=1", "novels/1/chapters?before=4", "novels/1/discussion"} {
			guest.api(t, "GET", p, nil, 200)
		}
		o := guest.api(t, "GET", "novels/1", nil, 200)
		for _, k := range []string{"id", "cover", "chapters"} {
			if _, ok := o[k].(json.Number); !ok {
				t.Fatalf("%s is %T", k, o[k])
			}
		}
		if num(o["chapters"]) != 12 {
			t.Fatalf("unexpected chapter count %v", o)
		}
		r := guest.api(t, "GET", "novels?group=1&min=7", nil, 200)
		for _, item := range r["data"].([]any) {
			if num(item.(map[string]any)["id"]) == 1 {
				t.Fatal("canonical count incorrect")
			}
		}
		guest.api(t, "GET", "novels?sort=invalid", nil, 422)
		guest.api(t, "GET", "novels?page=0", nil, 422)
	})
	t.Run("publication and entitlement boundaries", func(t *testing.T) {
		uri := func(id int64) string { return fmt.Sprintf("translations/%d/content", id) }
		guest.api(t, "GET", uri(free), nil, 200)
		guest.api(t, "GET", uri(paid), nil, 403)
		reader.api(t, "GET", uri(paid), nil, 200)
		reader.api(t, "GET", uri(locked), nil, 403)
		other.api(t, "GET", uri(paid), nil, 403)
		draft := one("SELECT id FROM translations WHERE state='draft' LIMIT 1")
		guest.api(t, "GET", uri(draft), nil, 404)
		invalid := client{server: srv, token: "expired"}
		invalid.api(t, "GET", "novels", nil, 401)
		guest.api(t, "POST", "orders", Row{}, 401)
		reader.api(t, "POST", "orders", Row{"kind": "unlock", "item": locked}, 503)
		w := reader.api(t, "GET", "wallet", nil, 200)
		if num(w["balance"]) != 120 || w["mode"] != "disabled" {
			t.Fatal(w)
		}
	})
	t.Run("translation discussion follows the reader entitlement", func(t *testing.T) {
		path := fmt.Sprintf("novels/1/discussion?translation=%d", paid)
		guest.api(t, "GET", path, nil, 403)
		other.api(t, "GET", path, nil, 403)
		reader.api(t, "GET", path, nil, 200)
		reader.api(t, "GET", fmt.Sprintf("novels/1/discussion?translation=%d", locked), nil, 403)
		guest.api(t, "GET", fmt.Sprintf("novels/1/discussion?translation=%d", free), nil, 200)
		body := Row{"kind": "comment", "body": "chapter comment", "translation_id": paid}
		other.api(t, "POST", "novels/1/discussion", body, 403)
		reader.api(t, "POST", "novels/1/discussion", body, 204)
		id := one("SELECT id FROM comments WHERE body='chapter comment' AND translation_id=$1", paid)
		replies := fmt.Sprintf("comments/%d/replies", id)
		other.api(t, "GET", replies, nil, 403)
		reader.api(t, "GET", replies, nil, 200)
		other.api(t, "POST", fmt.Sprintf("comments/%d/vote", id), Row{"value": 1}, 403)
		other.api(t, "POST", fmt.Sprintf("comments/%d/report", id), Row{"reason": "report"}, 403)
		body["parent_id"] = id
		other.api(t, "POST", "novels/1/discussion", body, 403)

		art := "comments/discussion-test.webp"
		q.exec("UPDATE comments SET image=$1 WHERE id=$2", art, id)
		dir := filepath.Join(s.Config.DataDir, "public", "comments")
		if e := os.MkdirAll(dir, 0700); e != nil {
			t.Fatal(e)
		}
		if e := os.WriteFile(filepath.Join(s.Config.DataDir, "public", art), []byte("test image"), 0600); e != nil {
			t.Fatal(e)
		}
		list := reader.api(t, "GET", path, nil, 200)
		if !strings.Contains(jsonString(list), "/api/v1/media/"+art) {
			t.Fatal("missing authenticated attachment URL")
		}
		status(t, reader.do("GET", "/api/v1/media/"+art, "", nil), 200)
		status(t, other.do("GET", "/api/v1/media/"+art, "", nil), 403)
		status(t, guest.do("GET", "/storage/"+art, "", nil), 403)
		guest.get(t, fmt.Sprintf("/comments/%d", id), 403)
		tg := q.one("SELECT chapter_id,group_id FROM translations WHERE id=$1", paid)
		page := guest.get(t, fmt.Sprintf("%s/chapter/%v?group=%v", slug, tg["chapter_id"], tg["group_id"]), 200)
		if strings.Contains(page, "id=\"discussion\"") || !strings.Contains(page, "این ترجمه قفل است") {
			t.Fatal("locked web chapter must show the purchase panel without comments")
		}
		other.api(t, "POST", "reactions", Row{"type": "chapter", "target": tg["chapter_id"], "translation_id": paid, "emoji": "love"}, 403)
	})
	t.Run("two-device progress conflict", func(t *testing.T) {
		uri := fmt.Sprintf("translations/%d/position", free)
		payload := Row{"base": 0, "revision": 1, "offset": 8, "paragraph": 0, "column": 8, "fraction": 0.25, "furthest": 25, "complete": false}
		var wg sync.WaitGroup
		results := make(chan int, 2)
		for range 2 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				c := client{server: srv, token: reader.token}
				w := c.do("PUT", "/api/v1/"+uri, "application/json", strings.NewReader(jsonString(payload)))
				results <- w.Code
			}()
		}
		wg.Wait()
		close(results)
		codes := map[int]int{}
		for code := range results {
			codes[code]++
		}
		if codes[200] != 1 || codes[409] != 1 {
			t.Fatal(codes)
		}
		payload["furthest"] = 80
		payload["complete"] = true
		payload["offset"] = 150
		r := reader.api(t, "PUT", uri, payload, 409)
		if num(r["base"]) != 1 || num(r["offset"]) != 8 || num(r["furthest"]) != 80 || r["complete"] != true {
			t.Fatal(r)
		}
		reader.api(t, "PUT", fmt.Sprintf("translations/%d/position", locked), payload, 403)
	})
	t.Run("recent translation follows opening time across delayed uploads", func(t *testing.T) {
		viewer := device(t, srv, "demo_2")
		newer := one("SELECT t.id" + variants + " AND n.slug='city-of-last-stars' AND ch.number=3 AND t.coin_price=0 LIMIT 1")
		ms := time.Now().Add(-time.Hour).Truncate(time.Second).UnixMilli()
		for i, id := range []int64{free, newer} {
			viewer.api(t, "PUT", fmt.Sprintf("translations/%d/position", id), Row{"base": 0, "revision": 1, "offset": 0, "fraction": 0, "furthest": 0, "complete": true, "opened_ms": ms + int64(2-i)}, 200)
		}
		if last := viewer.api(t, "GET", "novels/1/bookmark", nil, 200); num(last["last_translation"]) != free || num(last["last_opened_ms"]) != ms+2 {
			t.Fatal(last)
		}
		list := viewer.api(t, "GET", fmt.Sprintf("novels/1/chapters?translation=%d", free), nil, 200)
		for _, v := range list["data"].([]any) {
			r := v.(map[string]any)
			if (num(r["id"]) == free) != (r["read"] == true) {
				t.Fatal(r)
			}
		}
	})
	t.Run("bookmarks follows support and moderation", func(t *testing.T) {
		for _, path := range []string{"account", "owned", "library", "wallet", "inbox", "tickets", "novels/1/bookmark"} {
			reader.api(t, "GET", path, nil, 200)
		}
		reader.api(t, "PUT", "novels/1/bookmark", Row{"group_id": 999999}, 422)
		reader.api(t, "PUT", "novels/1/bookmark", Row{"active": true, "group_id": 1}, 200)
		reader.api(t, "PUT", "groups/1/follow", Row{"active": true}, 204)
		reader.api(t, "POST", "tickets", Row{"subject": "request", "body": "private question"}, 204)
		id := one("SELECT id FROM tickets WHERE subject='request'")
		request := httptest.NewRequest("POST", "/api/v1/tickets", strings.NewReader(`{"subject":"mobile ticket","body":"from the app"}`))
		request.Header.Set("Authorization", "Bearer "+reader.token)
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("Prefer", "return=representation")
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, request)
		status(t, w, 201)
		var created Row
		if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil {
			t.Fatal(err)
		}
		ref := str(created["reference"])
		if num(created["id"]) < 1 || ref == "" || created["status"] != ticketStates["open"] {
			t.Fatal(created)
		}
		list := reader.api(t, "GET", "tickets", nil, 200)
		if list["data"].([]any)[0].(map[string]any)["reference"] != ref || strings.Contains(jsonString(other.api(t, "GET", "tickets", nil, 200)), ref) {
			t.Fatal("new ticket must lead its owner's list")
		}
		thread := fmt.Sprintf("tickets/%d", num(created["id"]))
		reader.api(t, "POST", thread, Row{"body": "latest message"}, 204)
		messages := reader.api(t, "GET", thread+"?order=newest", nil, 200)
		if messages["data"].([]any)[0].(map[string]any)["body"] != "latest message" {
			t.Fatal(messages)
		}
		if messages["ticket"].(map[string]any)["status"] != ticketStates["in_progress"] {
			t.Fatal(messages)
		}
		draft := Row{"subject": "reconnect", "body": "saved exactly once", "operation": "fc9e1984-62e7-4463-8c28-08cc3ad0c7e2"}
		first := reader.api(t, "POST", "tickets", draft, 201)
		again := reader.api(t, "POST", "tickets", draft, 200)
		if first["id"] != again["id"] || num(q.one("SELECT COUNT(*) AS n FROM ticket_messages WHERE ticket_id=$1", first["id"])["n"]) != 1 {
			t.Fatal(first, again)
		}
		draft["body"] = "different"
		reader.api(t, "POST", "tickets", draft, 409)
		separate := other.api(t, "POST", "tickets", draft, 201)
		if separate["reference"] == first["reference"] {
			t.Fatal("operation shared across accounts")
		}
		other.api(t, "GET", fmt.Sprintf("tickets/%d", id), nil, 404)
		reader.api(t, "POST", fmt.Sprintf("tickets/%d", id), Row{"body": "follow-up", "status": "closed"}, 204)
		for _, text := range []string{"review-1", "review-2"} {
			reader.api(t, "POST", "novels/1/discussion", Row{"kind": "review", "body": text}, 204)
		}
		rid := one("SELECT id FROM comments WHERE body='review-2'")
		reader.api(t, "POST", fmt.Sprintf("comments/%d/vote", rid), Row{"value": 1}, 403)
		other.api(t, "POST", fmt.Sprintf("comments/%d/vote", rid), Row{"value": 1}, 204)
		other.api(t, "POST", fmt.Sprintf("comments/%d/report", rid), Row{"reason": "test"}, 204)
		reader.api(t, "POST", "reactions", Row{"type": "novel", "target": 1, "emoji": "love"}, 204)
		reader.api(t, "POST", "novels/1/rating", Row{"score": 8}, 204)
	})
	t.Run("browser csrf purchase and bookmark intentions", func(t *testing.T) {
		c := &client{server: srv}
		c.get(t, "/login", 200)
		csrf := c.csrf
		c.csrf = ""
		c.form(t, "/login", url.Values{"login": {"reader"}, "password": {"Noviman-demo-2026!"}}, 403)
		c.csrf = csrf
		c.form(t, "/store/1/checkout", nil, 303)
		w := c.form(t, "/login", url.Values{"login": {"reader"}, "password": {"Noviman-demo-2026!"}}, 303)
		if w.Header().Get("Location") != "/" {
			t.Fatal("financial intention replayed")
		}
		c.get(t, "/account", 200)
		for _, p := range []string{"/reading-list", "/notifications", "/tickets/NV-DEMO000001", "/wallet", slug} {
			c.get(t, p, 200)
		}
		c.get(t, "/workspace", 403)
		c.get(t, "/admin", 403)
		anon := &client{server: srv}
		anon.get(t, slug, 200)
		anon.form(t, slug+"/bookmark", nil, 303)
		w = anon.form(t, "/login", url.Values{"login": {"reader"}, "password": {"Noviman-demo-2026!"}}, 303)
		if w.Header().Get("Location") != slug {
			t.Fatal("bookmark continuation lost")
		}
	})
	t.Run("publisher ownership revisions scheduler and admin", func(t *testing.T) {
		editor := browser(t, srv, "translator")
		editor.get(t, "/workspace", 200)
		editor.get(t, "/workspace/new", 200)
		editor.get(t, "/workspace/2/edit", 403)
		vals := url.Values{"project_id": {"1"}, "number": {"55"}, "title": {"new translation"}, "body": {"protected draft"}, "state": {"draft"}, "version": {"0"}, "coin_price": {"0"}}
		w := editor.form(t, "/workspace", vals, 303)
		path := strings.TrimSuffix(w.Header().Get("Location"), "/edit")
		id := one("SELECT id FROM translations WHERE title='new translation'")
		guest.api(t, "GET", fmt.Sprintf("translations/%d/content", id), nil, 404)
		vals.Set("state", "scheduled")
		vals.Set("scheduled_at", time.Now().Add(48*time.Hour).UTC().Format("2006-01-02T15:04"))
		vals.Set("version", "1")
		editor.form(t, path, vals, 303)
		editor.form(t, path, vals, 409)
		editor.get(t, path+"/edit", 200)
		q.exec("UPDATE translations SET scheduled_at='2001-01-01 00:00:00' WHERE id=$1", id)
		n, e := s.PublishDue(ctx)
		if n != 1 || e != nil {
			t.Fatalf("publish %d %v", n, e)
		}
		n, e = s.PublishDue(ctx)
		if n != 0 || e != nil {
			t.Fatal(n, e)
		}
		guest.api(t, "GET", fmt.Sprintf("translations/%d/content", id), nil, 200)
		admin := browser(t, srv, "admin")
		admin.get(t, "/admin", 200)
		admin.get(t, "/tickets/NV-DEMO000001", 200)
		admin.form(t, "/tickets/NV-DEMO000001/reply", url.Values{"body": {"reply"}, "status": {"closed"}}, 303)
		report := q.one("SELECT id,comment_id FROM reports LIMIT 1")
		admin.form(t, fmt.Sprintf("/admin/reports/%v", report["id"]), url.Values{"action": {"hide"}}, 303)
		guest.api(t, "GET", fmt.Sprintf("comments/%v/replies", report["comment_id"]), nil, 404)
		admin.form(t, "/admin/novels", url.Values{"title": {"Test novel"}, "author": {"Test author"}, "slug": {"test-novel"}, "synopsis": {"Example text"}, "status": {"ongoing"}, "genres[]": {"1", "2"}, "cover": {"2"}}, 303)
		admin.form(t, "/admin/groups", url.Values{"name": {"Test group"}, "slug": {"test-group"}, "bio": {"Demo group"}, "owner": {"2"}}, 303)
		group := one("SELECT id FROM translation_groups WHERE slug='test-group'")
		novel := one("SELECT id FROM novels WHERE slug='test-novel'")
		admin.form(t, "/admin/projects", url.Values{"group_id": {str(group)}, "novel_id": {str(novel)}}, 303)
		editor.get(t, "/workspace/new", 200)
	})
	t.Run("comic admission revisions and image sanitization", func(t *testing.T) {
		dir := t.TempDir()
		img := image.NewRGBA(image.Rect(0, 0, 32, 1800))
		img.Set(0, 0, color.White)
		f, e := os.Create(filepath.Join(dir, "1.png"))
		if e != nil {
			t.Fatal(e)
		}
		if e = png.Encode(f, img); e != nil {
			t.Fatal(e)
		}
		f.Close()
		if e = s.ImportComic(ctx, paid, dir); e != nil {
			t.Fatal(e)
		}
		uri := fmt.Sprintf("translations/%d/content", paid)
		reader.api(t, "GET", uri, nil, 406)
		manifest := reader.api(t, "GET", uri+"?format=segments", nil, 200)
		panels := manifest["segments"].([]any)
		if len(panels) != 2 || manifest["body"] != nil {
			t.Fatal(manifest)
		}
		seg := fmt.Sprintf("translations/%d/segments/%v/%v", paid, manifest["revision"], panels[0].(map[string]any)["id"])
		w := reader.do("GET", "/api/v1/"+seg, "", nil)
		status(t, w, 200)
		if w.Header().Get("Content-Type") != "image/webp" || !bytes.HasPrefix(w.Body.Bytes(), []byte("RIFF")) {
			t.Fatal("invalid WebP")
		}
		other.api(t, "GET", seg, nil, 403)
		q.exec("UPDATE translations SET version=version+1 WHERE id=$1", paid)
		reader.api(t, "GET", seg, nil, 404)
		var b bytes.Buffer
		mw := multipart.NewWriter(&b)
		mw.WriteField("kind", "comment")
		mw.WriteField("body", "test attachment")
		part, e := mw.CreateFormFile("image", "art.png")
		if e != nil {
			t.Fatal(e)
		}
		png.Encode(part, img)
		mw.Close()
		w = reader.do("POST", "/api/v1/novels/1/discussion", mw.FormDataContentType(), &b)
		status(t, w, 204)
		r := q.one("SELECT image FROM comments WHERE body='test attachment'")
		w = guest.do("GET", "/storage/"+str(r["image"]), "", nil)
		status(t, w, 200)
		if !bytes.HasPrefix(w.Body.Bytes(), []byte("RIFF")) {
			t.Fatal("attachment not converted")
		}
	})
	t.Run("demo comic is repeatable", func(t *testing.T) {
		for range 2 {
			if e := s.DemoComic(ctx); e != nil {
				t.Fatal(e)
			}
		}
		id := one("SELECT t.id" + variants + " AND n.slug='mobile-demo-comic'")
		out := guest.api(t, "GET", fmt.Sprintf("translations/%d/content?format=segments", id), nil, 200)
		if len(out["segments"].([]any)) != 3 {
			t.Fatal(out)
		}
	})
	t.Run("register verify recover and revoke devices", func(t *testing.T) {
		c := &client{server: srv}
		pass := "New-password-123"
		c.api(t, "POST", "register", Row{"username": "HELLO", "email": "HELLO@example.test", "password": pass, "password_confirmation": pass, "role": "admin"}, 201)
		c.token = str(c.api(t, "POST", "session", Row{"login": "hello", "password": pass}, 200)["token"])
		c.api(t, "POST", "novels/1/rating", Row{"score": 6}, 403)
		link := func(kind string) string {
			t.Helper()
			files, e := filepath.Glob(filepath.Join(s.Config.DataDir, "mail", "*.txt"))
			if e != nil {
				t.Fatal(e)
			}
			for _, p := range files {
				b, _ := os.ReadFile(p)
				for _, line := range strings.Split(string(b), "\n") {
					if strings.Contains(line, kind) {
						u, e := url.Parse(line)
						if e != nil {
							t.Fatal(e)
						}
						return u.RequestURI()
					}
				}
			}
			t.Fatalf("no %s mail", kind)
			return ""
		}
		b := &client{server: srv}
		verify := link("/verify-email/")
		b.get(t, verify, 200)
		b.get(t, verify, 422)
		c.api(t, "POST", "novels/1/rating", Row{"score": 6}, 204)
		c.api(t, "PUT", "account", Row{"action": "phone", "phone": "+989123456789", "current_password": pass}, 204)
		change := Row{"action": "email", "email": "new-address@example.test", "current_password": "incorrect"}
		c.api(t, "PUT", "account", change, 403)
		change["current_password"] = pass
		c.api(t, "PUT", "account", change, 204)
		pending := c.api(t, "GET", "account", nil, 200)
		if pending["pending_email"] != change["email"] || pending["email"] != "hello@example.test" {
			t.Fatal(pending)
		}
		confirm := link("/account/confirm-email/")
		wrong := browser(t, srv, "translator")
		wrong.form(t, confirm, url.Values{}, 403)
		b.get(t, confirm, 200)
		if email := c.api(t, "GET", "account", nil, 200)["email"]; email != pending["email"] {
			t.Fatal("a link preview changed the email")
		}
		b.form(t, confirm, url.Values{}, 200)
		b.form(t, confirm, url.Values{}, 422)
		updated := c.api(t, "GET", "account", nil, 200)
		if updated["email"] != change["email"] || updated["pending_email"] != nil || updated["verified"] != true {
			t.Fatal(updated)
		}
		c.api(t, "POST", "recovery", Row{"email": change["email"]}, 204)
		reset := link("/reset-password/")
		u, _ := url.Parse(reset)
		b.get(t, reset, 200)
		data := url.Values{"email": {"new-address@example.test"}, "token": {filepath.Base(u.Path)}, "password": {"Changed-pass-456"}, "password_confirmation": {"Changed-pass-456"}}
		b.form(t, "/reset-password", data, 303)
		b.form(t, "/reset-password", data, 422)
		c.api(t, "GET", "account", nil, 401)
	})
	t.Run("coin unlock quotes, consent and idempotency", func(t *testing.T) {
		group := one("SELECT group_id AS id FROM translations WHERE id=$1", locked)
		from := one("SELECT t.id"+variants+" AND n.id=1 AND ch.number=3 AND t.group_id=$1", group)
		path := fmt.Sprintf("translations/%d/unlock", locked)
		draft := Row{"operation": "409784da-e667-4079-9a25-ccf8e3c29dea", "price": 9, "automatic": true, "from_translation": from}
		if got := reader.api(t, "POST", path, draft, 200); got["state"] != "price_changed" {
			t.Fatal(got)
		}
		draft["price"] = 10
		if got := reader.api(t, "POST", path, draft, 200); got["state"] != "confirmation_required" {
			t.Fatal(got)
		}
		reader.api(t, "PUT", "account/reader-settings", Row{"key": "auto_unlock", "value": true}, 200)
		balance := num(reader.api(t, "GET", "wallet", nil, 200)["balance"])
		if got := reader.api(t, "POST", path, draft, 200); got["state"] != "completed" || num(got["balance"]) != balance-10 {
			t.Fatal(got)
		}
		for _, op := range []string{"409784da-e667-4079-9a25-ccf8e3c29dea", "d529cf52-0f5d-48c1-a445-26840a42d13c"} {
			draft["operation"] = op
			if got := reader.api(t, "POST", path, draft, 200); got["state"] != "owned" || num(got["balance"]) != balance-10 {
				t.Fatal(got)
			}
		}
		draft["automatic"] = false
		if got := other.api(t, "POST", path, draft, 200); got["state"] != "insufficient" {
			t.Fatal(got)
		}
	})
	t.Run("group identity, personal reactions and alert preferences", func(t *testing.T) {
		reader.api(t, "PUT", "groups/1/follow", Row{"active": true}, 204)
		draft := Row{"title": "خبر", "body": "برنامهٔ گروه", "operation": "c3cc15ff-ad08-4d36-986c-e2c10038858f"}
		reader.api(t, "POST", "groups/1/posts", draft, 403)
		first := other.api(t, "POST", "groups/1/posts", draft, 200)
		again := other.api(t, "POST", "groups/1/posts", draft, 200)
		if err := s.DeliverNotifications(ctx, 20); err != nil {
			t.Fatal(err)
		}
		if first["id"] != again["id"] || !strings.Contains(jsonString(reader.api(t, "GET", "inbox", nil, 200)), "group_post") {
			t.Fatal(first, again)
		}
		post := Row{"type": "post", "target": first["id"], "emoji": "love"}
		for range 2 {
			r := reader.api(t, "PUT", "reactions", post, 200)
			if r["my_reaction"] != "love" || num(r["reactions"].(map[string]any)["love"]) != 1 {
				t.Fatal(r)
			}
		}
		list := guest.api(t, "GET", "groups/1/posts", nil, 200)
		if list["data"].([]any)[0].(map[string]any)["my_reaction"] != nil {
			t.Fatal(list)
		}
		post["emoji"] = ""
		if r := reader.api(t, "PUT", "reactions", post, 200); r["my_reaction"] != nil {
			t.Fatal(r)
		}
		reader.api(t, "PUT", "account/reader-settings", Row{"key": "group_alerts", "value": false}, 200)
		draft["operation"] = "dac5e1d4-05b3-4206-99d6-3a4ad32dde2a"
		draft["title"] = "Muted group post"
		other.api(t, "POST", "groups/1/posts", draft, 200)
		if err := s.DeliverNotifications(ctx, 20); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(jsonString(reader.api(t, "GET", "inbox", nil, 200)), str(draft["title"])) {
			t.Fatal("muted group sent an alert")
		}
		exact := reader.api(t, "GET", "groups/1/posts?post="+str(first["id"]), nil, 200)["data"].([]any)
		if len(exact) != 1 || exact[0].(map[string]any)["id"] != first["id"] {
			t.Fatal(exact)
		}
		guest.get(t, "/translators/mahnevis/posts", 200)
	})
	t.Run("ranked translator preferences, guest popularity and search", func(t *testing.T) {
		path := "account/group-preferences"
		guest.api(t, "GET", path, nil, 401)
		guestSeries := guest.api(t, "GET", "novels/1/groups", nil, 200)["data"].([]any)
		if len(guestSeries) < 2 {
			t.Fatal(guestSeries)
		}
		for i := 1; i < len(guestSeries); i++ {
			if num(guestSeries[i].(map[string]any)["follows_count"]) > num(guestSeries[i-1].(map[string]any)["follows_count"]) {
				t.Fatal("groups outside popularity order")
			}
		}
		first := guestSeries[len(guestSeries)-1].(map[string]any)
		second := guestSeries[0].(map[string]any)
		want := []any{first["id"], second["id"]}
		reader.api(t, "PUT", path, Row{"previous": []any{}, "ids": want}, 200)
		reader.api(t, "PUT", path, Row{"previous": []any{}, "ids": want}, 200)
		reader.api(t, "PUT", path, Row{"previous": []any{}, "ids": []any{}}, 409)
		reader.api(t, "PUT", path, Row{"previous": want, "ids": []any{first["id"], first["id"]}}, 422)
		reader.api(t, "PUT", path, Row{"previous": want, "ids": []any{999999999}}, 404)
		for _, url := range []string{path, "novels/1/groups", "novels/1/chapters?number=1"} {
			list := reader.api(t, "GET", url, nil, 200)["data"].([]any)
			key := "id"
			if strings.Contains(url, "chapters") {
				key = "group_id"
			}
			for i, id := range want {
				if list[i].(map[string]any)[key] != id {
					t.Fatal(url, list)
				}
			}
		}
		for _, endpoint := range []string{"groups", "novels/1/groups"} {
			matches := guest.api(t, "GET", endpoint+"?q="+url.QueryEscape(str(first["name"])), nil, 200)["data"].([]any)
			if len(matches) != 1 || matches[0].(map[string]any)["id"] != first["id"] {
				t.Fatal(matches)
			}
		}
		if len(other.api(t, "GET", path, nil, 200)["data"].([]any)) != 0 {
			t.Fatal("another account inherited the reader's ranking")
		}
		reader.api(t, "PUT", path, Row{"previous": want, "ids": []any{}}, 200)
	})
	t.Run("admin account lookup, activity isolation and repeat-safe wallet credits", func(t *testing.T) {
		local := NewServer(s)
		admin := browser(t, local, "admin")
		member := browser(t, local, "reader")
		staff := browser(t, local, "translator")
		target := one("SELECT id FROM users WHERE username='reader'")
		path := "/admin/users/" + str(target)
		for _, cl := range []*client{member, staff} {
			cl.get(t, "/admin/users", 403)
			cl.get(t, path, 403)
			cl.form(t, path+"/credits", url.Values{}, 403)
		}
		if html := admin.get(t, "/admin/users?q=reader", 200); !strings.Contains(html, path) {
			t.Fatal("reader not found in search")
		}
		for _, section := range []string{"purchases", "orders", "topups", "wallet", "series", "reading", "visits", "logins"} {
			html := admin.get(t, path+"?section="+section, 200)
			if !strings.Contains(html, "reader") || strings.Contains(html, "ZgotmplZ") {
				t.Fatal(section)
			}
		}
		if html := admin.get(t, path+"?section=logins", 200); !strings.Contains(html, "ورود موفق") {
			t.Fatal("missing login")
		}
		reader.api(t, "GET", fmt.Sprintf("translations/%d/content?format=segments", free), nil, 200)
		if len(q.rows("SELECT id FROM read_visits WHERE user_id=$1 AND translation_id=$2", target, free)) == 0 {
			t.Fatal("missing read visit")
		}
		before := num(reader.api(t, "GET", "wallet", nil, 200)["balance"])
		form := url.Values{"operation": {"1cc842fe-85ff-4005-97af-ccf14ea9778a"}, "coins": {"25"}, "reason": {"Test event credit"}}
		admin.form(t, path+"/credits", form, 303)
		admin.form(t, path+"/credits", form, 303)
		form.Set("coins", "26")
		admin.form(t, path+"/credits", form, 409)
		form.Set("coins", "0")
		admin.form(t, path+"/credits", form, 422)
		if balance := num(reader.api(t, "GET", "wallet", nil, 200)["balance"]); balance != before+25 {
			t.Fatal(balance, before)
		}
		if num(q.one("SELECT COUNT(*) AS n FROM audit_logs WHERE action='wallet.credit' AND subject=$1", str(target))["n"]) != 1 {
			t.Fatal("incorrect credit audit")
		}
		if !strings.Contains(admin.get(t, path+"?section=wallet", 200), "Test event credit") || strings.Contains(admin.get(t, path+"?section=topups", 200), "Test event credit") {
			t.Fatal("incorrect coin purchase history")
		}
	})
	t.Run("fixed format pricing survives editorial changes", func(t *testing.T) {
		admin := browser(t, NewServer(s), "admin")
		// Install a fresh, unpaid comic fixture and give the two formats distinct test rates.
		if err := s.DemoComic(ctx); err != nil {
			t.Fatal(err)
		}
		comic := one("SELECT p.id FROM projects p JOIN novels n ON n.id=p.novel_id WHERE n.slug='mobile-demo-comic'")
		admin.form(t, "/admin/chapter-rates", url.Values{"kind": {"comic"}, "coins": {"17"}}, 303)
		admin.form(t, "/admin/chapter-rates", url.Values{"kind": {"comic"}, "coins": {"25"}}, 409)
		novelProject := one("SELECT p.id FROM projects p JOIN novels n ON n.id=p.novel_id WHERE n.format='novel' ORDER BY p.id LIMIT 1")
		for _, f := range []struct{ project, price int64 }{{novelProject, 10}, {comic, 17}} {
			form := url.Values{"project_id": {str(f.project)}, "number": {"88"}, "title": {"Fixed rate sample"}, "body": {"sample"}, "state": {"published"}, "version": {"0"}, "paid": {"1"}}
			w := admin.form(t, "/workspace", form, 303)
			path := strings.TrimSuffix(w.Header().Get("Location"), "/edit")
			id := strings.TrimPrefix(path, "/workspace/")
			if price := num(q.one("SELECT coin_price FROM translations WHERE id=$1", id)["coin_price"]); price != f.price {
				t.Fatal(price, f.price)
			}
			form.Set("version", "1")
			form.Del("paid")
			admin.form(t, path, form, 422)
		}
	})

}
