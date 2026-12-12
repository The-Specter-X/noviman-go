package noviman

import (
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPermanentPurge(t *testing.T) {
	s, q := seededStore(t)
	srv := NewServer(s)
	reader := browser(t, srv, "reader")
	admin := browser(t, srv, "admin")
	row := q.one("SELECT n.id,n.slug,n.title,e.translation_id FROM entitlements e JOIN translations t ON t.id=e.translation_id JOIN chapters ch ON ch.id=t.chapter_id JOIN novels n ON n.id=ch.novel_id WHERE e.user_id=1")
	id, slug, tid := str(row["id"]), str(row["slug"]), row["translation_id"]
	q.exec("INSERT INTO read_visits(user_id,translation_id,created_at) VALUES(1,$1,now())", tid)
	q.exec("INSERT INTO reading_progress(user_id,translation_id,percent,opened_at) VALUES(1,$1,53,now())", tid)
	q.exec("INSERT INTO comic_segments(translation_id,revision,position,width,height,file) VALUES($1,1,0,10,10,'comics/archive/0.webp')", tid)
	q.exec("INSERT INTO comments(user_id,novel_id,body,image) VALUES(1,$1,'example','comments/test.webp')", id)
	q.exec("INSERT INTO comic_segments(translation_id,revision,position,width,height,file,remote) VALUES($1,2,0,10,10,'comics/recorded/0001.webp',true)", tid)
	files := []string{"private/comics/archive/0.webp", "public/comments/test.webp"}
	for _, file := range files {
		path := filepath.Join(s.Config.DataDir, file)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("fixture"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	view := "/staff/series/" + id
	purge := "/admin/series/" + id + "/purge"
	reader.form(t, purge, url.Values{}, 403)
	factor := q.one("SELECT user_id,secret,last_step FROM staff_mfa")
	secret := s.openFactor(num(factor["user_id"]), str(factor["secret"]))
	last := num(factor["last_step"])
	data := url.Values{"confirm": {slug}, "version": {"0"}, "reason": {"test only"}, "current_password": {"Noviman-demo-2026!"}, "code": {totp(secret, last)}}
	admin.form(t, purge, data, 409)
	admin.form(t, view+"/visibility", url.Values{"action": {"suspend"}, "version": {"0"}, "reason": {"review"}}, 303)
	admin.form(t, view+"/visibility", url.Values{"action": {"delete"}, "version": {"1"}, "reason": {"decision"}, "confirm": {slug}}, 303)
	if !strings.Contains(admin.get(t, view, 200), purge) {
		t.Fatal("purge form missing")
	}
	data.Set("version", "2")
	admin.form(t, purge, data, 403)
	data.Set("code", totp(secret, last+1))
	data.Set("confirm", "incorrect")
	admin.form(t, purge, data, 422)
	data.Set("confirm", slug)
	admin.form(t, purge, data, 303)
	admin.get(t, view, 404)
	reader.get(t, "/novels/"+slug, 404)
	if q.find("SELECT 1 FROM translations WHERE id=$1", tid) != nil || q.find("SELECT 1 FROM novels WHERE id=$1", id) != nil {
		t.Fatal("content left behind")
	}
	q.one("SELECT 1 FROM reading_progress WHERE translation_id=$1 AND percent=53", tid)
	q.one("SELECT 1 FROM read_visits WHERE translation_id=$1", tid)
	q.one("SELECT 1 FROM entitlements WHERE translation_id=$1", tid)
	q.one("SELECT 1 FROM audit_logs WHERE action='series.purge'")
	if !strings.Contains(reader.get(t, "/account/removed", 200), str(row["title"])) {
		t.Fatal("receipt label missing")
	}
	if strings.Contains(browser(t, srv, "demo_4").get(t, "/account/removed", 200), str(row["title"])) {
		t.Fatal("another reader received history")
	}
	for _, section := range []string{"purchases", "series", "visits", "reading"} {
		if !strings.Contains(admin.get(t, "/admin/users/1?section="+section, 200), str(row["title"])) {
			t.Fatalf("missing series from %s", section)
		}
	}
	q.one("SELECT 1 FROM remote_removals WHERE filename='comics/recorded/0001.webp'")
	if err := s.CleanRemovedMedia(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		if _, err := os.Stat(filepath.Join(s.Config.DataDir, file)); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("media left behind")
		}
	}
	if q.find("SELECT 1 FROM media_removals") != nil {
		t.Fatal("queue should be empty")
	}
}

func TestMediaRemovalScope(t *testing.T) {
	s, q := seededStore(t)
	for _, file := range []string{"../outside.webp", "comments/../test.webp", "comments/test.txt", "/tmp/xx.webp", "comics/test.webp"} {
		if s.removeMedia("public", file) == nil {
			t.Fatal("unsafe path accepted")
		}
	}
	q.exec("INSERT INTO media_removals(area,filename) VALUES ('public','../bad.webp'),('public','comments/already-deleted.webp')")
	if s.CleanRemovedMedia(t.Context()) == nil {
		t.Fatal("expected unsafe file error")
	}
	q.one("SELECT 1 FROM media_removals WHERE attempts=1 AND next_attempt>now()")
	if q.find("SELECT 1 FROM media_removals WHERE attempts=0") != nil {
		t.Fatal("missing file retried unnecessarily")
	}
}
