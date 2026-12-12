package noviman

import (
	"context"
	"encoding/base64"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAccountMailQueue(t *testing.T) {
	s, q := seededStore(t)
	attempts := 0
	var delivered string
	s.Config.SendMail = func(_ context.Context, to, kind, link string) error {
		attempts++
		if to != "test@example.test" || kind != "verify" {
			t.Fatal("unexpected recipient")
		}
		if attempts == 1 {
			return errors.New("private transport response")
		}
		delivered = link
		return nil
	}
	server := NewServer(s)
	guest := client{server: server}
	const pass = "Registration#2026"
	guest.api(t, "POST", "register", Row{"username": "new_reader", "email": "test@example.test", "password": pass, "password_confirmation": pass}, 201)
	if attempts != 0 {
		t.Fatal("mail sent inside HTTP request")
	}
	if _, err := os.Stat(filepath.Join(s.Config.DataDir, "mail")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("link copied to disk")
	}
	if sent, err := s.DeliverMail(t.Context()); sent || err == nil || strings.Contains(err.Error(), "private transport") {
		t.Fatal("mail error not handled safely")
	}
	if sent, err := s.DeliverMail(t.Context()); sent || err != nil || attempts != 1 {
		t.Fatal("retry without backoff")
	}
	q.exec("UPDATE mail_links SET next_attempt=now()")
	if sent, err := s.DeliverMail(t.Context()); !sent || err != nil || attempts != 2 {
		t.Fatal("mail not retried")
	}
	if sent, err := s.DeliverMail(t.Context()); sent || err != nil {
		t.Fatal("duplicate delivery")
	}
	u, err := url.Parse(delivered)
	if err != nil || !strings.HasPrefix(u.Path, "/verify-email/") {
		t.Fatal("bad verification link")
	}
	q.one("SELECT 1 FROM mail_links WHERE digest=$1 AND delivery_nonce IS NULL", digest(filepath.Base(u.Path)))
	guest.get(t, u.Path, 200)
	guest.get(t, u.Path, 422)
	q.one("SELECT 1 FROM users WHERE username='new_reader' AND email_verified_at IS NOT NULL")
	guest.api(t, "POST", "recovery", Row{"email": "test@example.test"}, 204)
	q.exec("UPDATE mail_links SET expires=now()-interval '1 minute'")
	if sent, err := s.DeliverMail(t.Context()); sent || err != nil || attempts != 2 {
		t.Fatal("expired link sent")
	}
}

func TestMailConfiguration(t *testing.T) {
	if sender, err := SMTP("", "", "", ""); sender != nil || err != nil {
		t.Fatal("preview mode")
	}
	for _, from := range []string{"", "missing", "test@example.test\r\nBcc: x@example.test"} {
		if _, err := SMTP("mail.example.test:465", from, "username", "secret"); err == nil {
			t.Fatal("invalid configuration accepted")
		}
	}
	if sender, err := SMTP("mail.example.test:465", "test@example.test", "username", "secret"); sender == nil || err != nil {
		t.Fatal("SMTP config rejected")
	}
	link := "https://example.test/verify-email/" + strings.Repeat("f", 64)
	raw, err := base64.StdEncoding.DecodeString(mailBody("موضوع", link))
	if err != nil || !strings.Contains(string(raw), link) {
		t.Fatal("missing link")
	}
}
