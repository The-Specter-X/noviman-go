package noviman

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSecureDownloadFormat(t *testing.T) {
	for _, u := range []string{"", "http://dl.example.test", "https://user@dl.example.test", "https://dl.example.test/path", "https://dl.example.test?query", "https://dl.example.test:5000", "https://dl.example.test;"} {
		if _, err := NewComicHost(u, "secret"); err == nil {
			t.Fatal("bad origin accepted")
		}
	}
	host, err := NewComicHost("https://dl.example.test/", "example-only")
	if err != nil {
		t.Fatal(err)
	}
	file := "comics/" + strings.Repeat("a", 32) + "/0001.webp"
	got := host.link(file, "192.0.2.10", 1800000000)
	// Known result from an independent implementation of the published formula.
	expected := "https://dl.example.test/" + file + "?md5=7315mDZ00SIXyCXhcGC_hg&expires=1800000000"
	if got != expected || got == host.link(file, "192.0.2.11", 1800000000) {
		t.Fatal("unexpected IP-bound signature")
	}
}

func TestParspackChapter(t *testing.T) {
	s, q := seededStore(t)
	src := t.TempDir()
	dest := filepath.Join(t.TempDir(), "prepared")
	for _, w := range []int{10, 2} {
		if err := saveWebP(filepath.Join(src, fmt.Sprintf("%d.webp", w)), image.NewRGBA(image.Rect(0, 0, w, 70))); err != nil {
			t.Fatal(err)
		}
	}
	if err := PrepareComic(src, dest); err != nil {
		t.Fatal(err)
	}
	meta := filepath.Join(dest, "manifest.json")
	raw, err := os.ReadFile(meta)
	var m comicManifest
	if err != nil || json.Unmarshal(raw, &m) != nil || len(m.Panels) != 2 || m.Panels[0].Width != 2 {
		t.Fatal("bad manifest or file order")
	}
	original, err := os.ReadFile(filepath.Join(src, "2.webp"))
	if err != nil {
		t.Fatal(err)
	}
	prepared, err := os.ReadFile(filepath.Join(dest, m.file(0)))
	if err != nil || !bytes.Equal(prepared, original) {
		t.Fatal("prepared WebP was changed")
	}
	target := q.one("SELECT t.id,t.chapter_id,t.group_id,ch.novel_id,n.slug FROM entitlements e JOIN translations t ON t.id=e.translation_id JOIN chapters ch ON ch.id=t.chapter_id JOIN novels n ON n.id=ch.novel_id WHERE e.user_id=1")
	id := num(target["id"])
	if s.RegisterComic(t.Context(), id, meta) == nil {
		t.Fatal("missing host accepted")
	}
	s.Config.ComicHost, err = NewComicHost("https://dl.example.test", "example-only")
	if err != nil {
		t.Fatal(err)
	}
	if s.RegisterComic(t.Context(), id, meta) == nil {
		t.Fatal("accidental novel to comic conversion")
	}
	q.exec("UPDATE novels SET format='comic' WHERE id=$1", target["novel_id"])
	if err = s.RegisterComic(t.Context(), id, meta); err != nil {
		t.Fatal(err)
	}
	if s.RegisterComic(t.Context(), id, meta) == nil {
		t.Fatal("folder reuse accepted")
	}
	m.Folder = "../arbitrary"
	bad, _ := json.Marshal(m)
	if err = os.WriteFile(meta, bad, 0600); err != nil {
		t.Fatal(err)
	}
	if s.RegisterComic(t.Context(), id, meta) == nil {
		t.Fatal("invalid path accepted")
	}
	srv := NewServer(s)
	guest := &client{server: srv}
	other := device(t, srv, "translator")
	reader := device(t, srv, "reader")
	base := "translations/" + str(id)
	content := base + "/content?format=segments&navigation=1"
	guest.api(t, "GET", content, nil, 403)
	other.api(t, "GET", content, nil, 403)
	result := reader.api(t, "GET", content, nil, 200)
	first := result["segments"].([]any)[0].(map[string]any)
	panel := str(first["id"])
	uri, err := url.Parse(str(first["url"]))
	if err != nil || uri.Host != "dl.example.test" || uri.Scheme != "https" || !strings.HasPrefix(uri.Path, "/comics/") || len(uri.Query().Get("md5")) != 22 || first["file"] != nil || strings.Contains(jsonString(result), "example-only") {
		t.Fatal("bad signed manifest")
	}
	if ttl := num(uri.Query().Get("expires")) - time.Now().Unix(); ttl < 110 || ttl > 120 {
		t.Fatal("wrong lifetime")
	}
	rev := str(result["revision"])
	links := base + "/segments/" + rev + "/links"
	guest.api(t, "GET", links, nil, 403)
	other.api(t, "GET", links, nil, 403)
	reader.api(t, "GET", links, nil, 200)
	reader.api(t, "GET", base+"/segments/"+rev+"/"+panel, nil, 404)
	if num(q.one("SELECT count(*) AS n FROM read_visits WHERE user_id=1 AND translation_id=$1", id)["n"]) != 1 {
		t.Fatal("refresh counted an extra read")
	}
	web := browser(t, srv, "reader")
	page := web.do("GET", chapterURL(target, target["chapter_id"], target["group_id"]), "", nil)
	status(t, page, 200)
	if !strings.Contains(page.Header().Get("Content-Security-Policy"), "img-src 'self' https://dl.example.test") {
		t.Fatal("media CSP missing")
	}
	path := "/reader/" + str(id) + "/segments/" + rev + "/" + panel
	guest.get(t, path, 403)
	redirect := web.do("GET", path, "", nil)
	status(t, redirect, 307)
	if !strings.HasPrefix(redirect.Header().Get("Location"), "https://dl.example.test/") || !strings.Contains(redirect.Header().Get("Cache-Control"), "no-store") {
		t.Fatal("unsafe image redirect")
	}
	q.exec("UPDATE translations SET version=version+1 WHERE id=$1", id)
	reader.api(t, "GET", links, nil, 404)
	q.exec("UPDATE novels SET visibility='suspended' WHERE id=$1", target["novel_id"])
	reader.api(t, "GET", content, nil, 404)
	web.get(t, path, 404)
}
