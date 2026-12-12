package noviman

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"mime"
	"net"
	"net/mail"
	"net/smtp"
	"net/url"
	"strings"
	"time"
)

type MailSender func(ctx context.Context, to, kind, link string) error

// Use implicit TLS only. Never send credentials or account links over a
// cleartext connection, or write provider replies to the server logs.
func SMTP(addr, from, user, password string) (MailSender, error) {
	if addr == "" && from == "" && user == "" && password == "" {
		return nil, nil
	}
	host, port, err := net.SplitHostPort(addr)
	sender, parseErr := mail.ParseAddress(from)
	if err != nil || host == "" || port == "" || parseErr != nil || sender.Address != from || user == "" || password == "" || strings.ContainsAny(from, "\r\n") {
		return nil, errors.New("configure NOVIMAN_SMTP_ADDR (host:465), NOVIMAN_SMTP_FROM, NOVIMAN_SMTP_USER and NOVIMAN_SMTP_PASSWORD together")
	}
	return func(ctx context.Context, to, kind, link string) error {
		subject := map[string]string{"verify": "تأیید ایمیل نویمان", "email": "تأیید ایمیل جدید نویمان", "reset": "بازیابی رمز نویمان"}[kind]
		recipient, err := mail.ParseAddress(to)
		if err != nil || recipient.Address != to || subject == "" || strings.ContainsAny(to+link, "\r\n") {
			return errors.New("invalid mail envelope")
		}
		ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
		defer cancel()
		dialer := tls.Dialer{Config: &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}}
		conn, err := dialer.DialContext(ctx, "tcp", addr)
		if err != nil {
			return err
		}
		defer conn.Close()
		deadline, _ := ctx.Deadline()
		if err = conn.SetDeadline(deadline); err != nil {
			return err
		}
		stop := context.AfterFunc(ctx, func() { conn.Close() })
		defer stop()
		client, err := smtp.NewClient(conn, host)
		if err != nil {
			return err
		}
		defer client.Close()
		if err = client.Auth(smtp.PlainAuth("", user, password, host)); err != nil {
			return err
		}
		if err = client.Mail(from); err != nil {
			return err
		}
		if err = client.Rcpt(to); err != nil {
			return err
		}
		w, err := client.Data()
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(w, "From: Noviman <%s>\r\nTo: <%s>\r\nDate: %s\r\nSubject: %s\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=UTF-8\r\nContent-Transfer-Encoding: base64\r\n\r\n%s", from, to, now().Format(time.RFC1123Z), mime.BEncoding.Encode("UTF-8", subject), mailBody(subject, link))
		if err != nil {
			return err
		}
		if err = w.Close(); err != nil {
			return err
		}
		_ = client.Quit()
		return nil
	}, nil
}

func mailBody(subject, link string) string {
	b := base64.StdEncoding.EncodeToString([]byte(subject + "\r\n\r\n" + link + "\r\n\r\nاین پیوند از زمان درخواست تا یک ساعت و فقط یک بار معتبر است. اگر شما درخواست نکرده‌اید این پیام را نادیده بگیرید.\r\n"))
	var out strings.Builder
	for len(b) > 76 {
		out.WriteString(b[:76] + "\r\n")
		b = b[76:]
	}
	out.WriteString(b + "\r\n")
	return out.String()
}

func (s *Store) accountLink(kind, email, t string) string {
	path := map[string]string{"verify": "/verify-email/", "reset": "/reset-password/", "email": "/account/confirm-email/"}[kind]
	link := strings.TrimRight(s.Config.Origin, "/") + path + t
	if kind == "reset" {
		link += "?email=" + url.QueryEscape(email)
	}
	return link
}

// A queued job contains only a nonce and a digest. A database copy by itself
// cannot produce the live link. Clear the nonce as soon as the relay accepts it.
func (s *Store) deliveryToken(uid int64, kind, email, nonce string) string {
	require(len(s.Config.MFAKey) == 32, 503, "کلید سرور تنظیم نشده است")
	mac := hmac.New(sha256.New, s.Config.MFAKey)
	fmt.Fprintf(mac, "noviman/account-link/v1\x00%d\x00%s\x00%s\x00%s", uid, kind, email, nonce)
	return hex.EncodeToString(mac.Sum(nil))
}

// Lease one job without holding a database connection during SMTP. Replacing,
// consuming or expiring the link cancels outstanding retries. A timeout after
// acceptance can deliver the same single-use link twice.
func (s *Store) DeliverMail(ctx context.Context) (sent bool, err error) {
	if s.Config.SendMail == nil {
		return false, nil
	}
	defer commandError(&err)
	q := queries{ctx, s.DB}
	r := q.find(`UPDATE mail_links SET next_attempt=now()+interval '1 minute'
 WHERE digest=(SELECT digest FROM mail_links WHERE delivery_nonce IS NOT NULL
 AND expires>now() AND next_attempt<=now() ORDER BY next_attempt LIMIT 1 FOR UPDATE SKIP LOCKED)
 RETURNING digest,user_id,kind,email,delivery_nonce`)
	if r == nil {
		return false, nil
	}
	kind, email := str(r["kind"]), str(r["email"])
	t := s.deliveryToken(num(r["user_id"]), kind, email, str(r["delivery_nonce"]))
	if digest(t) != str(r["digest"]) {
		return false, errors.New("account link key mismatch")
	}
	if e := s.Config.SendMail(ctx, email, kind, s.accountLink(kind, email, t)); e != nil {
		return false, errors.New("SMTP delivery failed, retry scheduled")
	}
	q.exec("UPDATE mail_links SET delivery_nonce=NULL,next_attempt=NULL WHERE digest=$1", r["digest"])
	return true, nil
}
