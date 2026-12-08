package noviman

import (
	"net/mail"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/crypto/bcrypt"
)

var usernameRE = regexp.MustCompile("^[a-z0-9_]{3,30}$")
var phoneRE = regexp.MustCompile("^\\+98[0-9]{10}$")

const passwordPrefix = "noviman-sha256:"

func passwordHash(p string) string {
	prefix := ""
	if len(p) > 72 {
		p = digest(p)
		prefix = passwordPrefix
	}
	b, e := bcrypt.GenerateFromPassword([]byte(p), bcrypt.DefaultCost)
	check(e)
	return prefix + string(b)
}
func matches(hash, p string) bool {
	if strings.HasPrefix(hash, passwordPrefix) {
		hash = strings.TrimPrefix(hash, passwordPrefix)
		p = digest(p)
	}
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(p)) == nil
}
func (c *call) newPassword() string {
	v := c.text("password", 128, true)
	require(utf8.RuneCountInString(v) >= 10 && v == c.text("password_confirmation", 128, true), 422, "password")
	return passwordHash(v)
}
func (c *call) email() string {
	v := strings.ToLower(c.text("email", 254, true))
	a, e := mail.ParseAddress(v)
	require(e == nil && a.Address == v, 422, "email")
	return v
}
func (c *call) phone() any {
	p := c.text("phone", 16, false)
	require(p == "" || phoneRE.MatchString(p), 422, "phone")
	return nullable(p)
}
func (c *call) recordLogin(uid any, success bool) {
	channel := "web"
	if c.api {
		channel = "android"
	}
	c.exec("INSERT INTO go_login_history(user_id,channel,success,created_at) VALUES(?,?,?,?)", uid, channel, success, now())
}
func (c *call) sessionFor(u Row) any {
	c.recordLogin(u["id"], true)
	if c.api {
		return Row{"id": u["id"], "username": u["username"], "token": c.newSession(u["id"], "device", 30)}
	}
	old := c.one("SELECT bookmark,bookmark_until FROM go_sessions WHERE digest=?", c.session["digest"])
	c.exec("DELETE FROM go_sessions WHERE digest=?", c.session["digest"])
	c.newSession(u["id"], "web", 30)
	if num(old["bookmark_until"]) > time.Now().Unix() {
		n := c.find("SELECT id,slug FROM novels WHERE id=? AND published_at<=CURRENT_TIMESTAMP", old["bookmark"])
		if n != nil {
			c.uid = num(u["id"])
			c.writeBookmark(n["id"], Row{"active": true})
			return redirect(novelURL(n))
		}
	}
	return redirect("/")
}
func login(c *call) any {
	name := strings.ToLower(c.text("login", 254, true))
	p := c.text("password", 128, true)
	u := c.find("SELECT id,username,password FROM users WHERE username=? OR email=?", name, name)
	hash := "$2a$10$N9qo8uLOickgx2ZMRZoMyeIjZAgcfl7p92ldGxad68LJZdL17lhWy"
	if u != nil {
		hash = str(u["password"])
	}
	valid := matches(hash, p)
	if u != nil && !valid {
		c.recordLogin(u["id"], false)
	}
	require(u != nil && valid, 401, "مشخصات ورود نادرست است")
	var out any
	c.atomic(func() {
		c.lockUser(num(u["id"]))
		require(c.one("SELECT password FROM users WHERE id=?", u["id"])["password"] == hash, 401, "دوباره وارد شوید")
		out = c.sessionFor(u)
	})
	return out
}
func logout(c *call) any {
	c.exec("DELETE FROM go_sessions WHERE digest=?", c.session["digest"])
	if !c.api {
		return redirect("/")
	}
	return nil
}
func register(c *call) any {
	name := strings.ToLower(c.text("username", 30, true))
	require(usernameRE.MatchString(name), 422, "username")
	email := c.email()
	pass := c.newPassword()
	phone := c.phone()
	var out any
	c.atomic(func() {
		require(c.find("SELECT id FROM users WHERE username=? OR email=?", name, email) == nil, 422, "نام کاربری یا ایمیل در دسترس نیست")
		uid := c.insert("INSERT INTO users(username,name,email,password,phone,created_at,updated_at) VALUES(?,?,?,?,?,?,?)", name, name, email, pass, phone, now(), now())
		c.issueLink(uid, email, "verify")
		if c.api {
			c.status = 201
			out = Row{"created": true}
		} else {
			out = c.sessionFor(Row{"id": uid, "username": name})
		}
	})
	return out
}
func account(c *call) any {
	return Row{"id": c.uid, "username": c.user["username"], "email": c.user["email"], "phone": c.user["phone"], "pending_email": c.user["pending_email"], "verified": c.user["email_verified_at"] != nil, "balance": c.balance()}
}
func (c *call) issueLink(uid int64, email, kind string) {
	t := token()
	c.exec("DELETE FROM go_mail_links WHERE user_id=? AND kind=?", uid, kind)
	c.exec("INSERT INTO go_mail_links(digest,user_id,kind,email,expires) VALUES(?,?,?,?,?)", digest(t), uid, kind, email, time.Now().Add(time.Hour).Unix())
	path := map[string]string{"verify": "/verify-email/", "reset": "/reset-password/", "email": "/account/confirm-email/"}[kind]
	link := strings.TrimRight(c.s.Config.Origin, "/") + path + t
	if kind == "reset" {
		link += "?email=" + url.QueryEscape(email)
	}
	// Spool local-preview messages only after their one-time link commits.
	c.after = append(c.after, func() {
		dir := filepath.Join(c.s.Config.DataDir, "mail")
		check(os.MkdirAll(dir, 0700))
		f, e := os.CreateTemp(dir, "message-*.txt")
		check(e)
		_, e = f.WriteString("To: " + email + "\n\n" + link + "\n")
		closeErr := f.Close()
		check(e)
		check(closeErr)
	})
}
func sendVerification(c *call) any {
	c.atomic(func() {
		c.lockUser(c.uid)
		u := c.one("SELECT email,email_verified_at FROM users WHERE id=?", c.uid)
		if u["email_verified_at"] == nil {
			c.issueLink(c.uid, str(u["email"]), "verify")
		}
	})
	return nil
}
func recoverAccount(c *call) any {
	email := c.email()
	c.atomic(func() {
		if u := c.find("SELECT id FROM users WHERE email=?", email); u != nil {
			c.lockUser(num(u["id"]))
			c.issueLink(num(u["id"]), email, "reset")
		}
	})
	if !c.api {
		return Row{"title": "بازیابی حساب", "message": "اگر حسابی با این ایمیل وجود داشته باشد، پیوند بازیابی ارسال می‌شود."}
	}
	return nil
}
func (c *call) replacePassword(uid int64, hash string) {
	c.exec("UPDATE users SET password=?,remember_token=NULL,updated_at=? WHERE id=?", hash, now(), uid)
	c.exec("DELETE FROM go_sessions WHERE user_id=?", uid)
	c.exec("DELETE FROM go_mail_links WHERE user_id=?", uid)
}
func updateAccount(c *call) any {
	action := c.choice("action", "phone", "password", "email")
	p := c.text("current_password", 128, true)
	c.atomic(func() {
		c.lockUser(c.uid)
		u := c.one("SELECT password FROM users WHERE id=?", c.uid)
		require(matches(str(u["password"]), p), 403, "رمز فعلی نادرست است")
		switch action {
		case "phone":
			_, ok := c.form["phone"]
			require(ok, 422, "phone")
			c.exec("UPDATE users SET phone=? WHERE id=?", c.phone(), c.uid)
		case "password":
			c.replacePassword(c.uid, c.newPassword())
		case "email":
			email := c.email()
			require(email != c.user["email"], 422, "ایمیل جدید با نشانی فعلی یکسان است")
			require(c.find("SELECT id FROM users WHERE email=? AND id<>?", email, c.uid) == nil, 422, "email")
			c.exec("UPDATE users SET pending_email=? WHERE id=?", email, c.uid)
			c.issueLink(c.uid, email, "email")
		}
	})
	return nil
}
func (c *call) consumeLink(t, kind string, fn func(Row)) {
	require(len(t) == 64, 422, "پیوند نامعتبر است")
	c.atomic(func() {
		link := c.find("SELECT user_id FROM go_mail_links WHERE digest=? AND kind=?", digest(t), kind)
		require(link != nil, 422, "پیوند نامعتبر است")
		c.lockUser(num(link["user_id"]))
		r := c.find("SELECT email,user_id FROM go_mail_links WHERE digest=? AND kind=? AND expires>?", digest(t), kind, time.Now().Unix())
		require(r != nil, 422, "پیوند منقضی شده است")
		res := c.exec("DELETE FROM go_mail_links WHERE digest=?", digest(t))
		n, e := res.RowsAffected()
		check(e)
		require(n == 1, 422, "پیوند مصرف شده است")
		fn(r)
	})
}
func emailChangePage(c *call) any {
	t := c.r.PathValue("token")
	require(len(t) == 64, 422, "پیوند نامعتبر است")
	link := c.find("SELECT user_id FROM go_mail_links WHERE digest=? AND kind='email' AND expires>?", digest(t), time.Now().Unix())
	require(link != nil, 422, "پیوند نامعتبر یا منقضی شده است")
	require(c.uid == 0 || c.uid == num(link["user_id"]), 403, "حساب اشتباه است")
	c.w.Header().Set("Referrer-Policy", "no-referrer")
	return Row{"title": "تأیید نشانی ایمیل جدید"}
}
func confirmEmail(c *call) any {
	kind := "verify"
	if strings.HasPrefix(c.r.URL.Path, "/account/") {
		kind = "email"
	}
	c.consumeLink(c.r.PathValue("token"), kind, func(link Row) {
		uid := num(link["user_id"])
		require(c.uid == uid || c.uid == 0, 403, "حساب اشتباه است")
		u := c.one("SELECT email,pending_email FROM users WHERE id=?", uid)
		if kind == "email" {
			require(u["pending_email"] == link["email"], 422, "ایمیل نامعتبر")
			c.exec("UPDATE users SET email=?,pending_email=NULL,email_verified_at=? WHERE id=?", link["email"], now(), uid)
		} else {
			require(u["email"] == link["email"], 422, "ایمیل نامعتبر")
			c.exec("UPDATE users SET email_verified_at=? WHERE id=?", now(), uid)
		}
	})
	if c.uid == 0 {
		return Row{"title": "ایمیل تأیید شد", "message": "نشانی ایمیل تأیید شد. می‌توانید به برنامه برگردید."}
	}
	return redirect("/account")
}
func resetPassword(c *call) any {
	email := c.email()
	h := c.newPassword()
	c.consumeLink(c.text("token", 64, true), "reset", func(link Row) {
		require(link["email"] == email && c.find("SELECT id FROM users WHERE id=? AND email=?", link["user_id"], email) != nil, 422, "پیوند نامعتبر")
		c.replacePassword(num(link["user_id"]), h)
	})
	return redirect("/login")
}
