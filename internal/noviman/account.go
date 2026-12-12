package noviman

import (
	"net/mail"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"
)

var usernameRE = regexp.MustCompile("^[A-Za-z0-9_]{3,30}$")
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

const passwordHelp = "رمز باید ۱۰ تا ۱۲۸ نویسهٔ انگلیسی و دست‌کم یک حرف بزرگ، یک حرف کوچک، یک رقم و یک نماد مانند @ یا # داشته باشد. از فاصله استفاده نکنید."

// Check the original bytes. Neither case folding nor trimming may convert
// rejected characters to accepted ASCII, or change a password before hashing.
func validNewPassword(value string) bool {
	if len(value) < 10 || len(value) > 128 {
		return false
	}
	var upper, lower, digit, symbol bool
	for i := 0; i < len(value); i++ {
		c := value[i]
		switch {
		case c < '!' || c > '~':
			return false
		case c >= 'A' && c <= 'Z':
			upper = true
		case c >= 'a' && c <= 'z':
			lower = true
		case c >= '0' && c <= '9':
			digit = true
		default:
			symbol = true
		}
	}
	return upper && lower && digit && symbol
}

func (c *call) newPassword() string {
	v, ok := c.form["password"].(string)
	require(ok && validNewPassword(v), 422, passwordHelp)
	require(v == c.text("password_confirmation", 128, true), 422, "رمزهای عبور یکسان نیستند.")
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
	c.exec("INSERT INTO login_history(user_id,channel,success,created_at) VALUES($1,$2,$3,$4)", uid, channel, success, now())
}
func (c *call) sessionFor(u Row) any {
	c.recordLogin(u["id"], true)
	if c.api {
		return Row{"id": u["id"], "username": u["username"], "token": c.newSession(u["id"], "device", 30)}
	}
	old := c.one("DELETE FROM sessions WHERE digest=$1 RETURNING bookmark,bookmark_until>now() AS fresh", c.session["digest"])
	days := 30
	if u["privileged"] == true {
		days = 1
	}
	c.newSession(u["id"], "web", days)
	if u["privileged"] == true {
		c.exec("UPDATE sessions SET mfa_verified=true WHERE digest=$1", c.session["digest"])
		return redirect("/account")
	}
	if old["fresh"] == true {
		n := c.find("SELECT id,slug FROM published_novels WHERE id=$1", old["bookmark"])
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
	u := c.find("SELECT id,username,password FROM users WHERE lower(username)=$1 OR lower(email)=$2", name, name)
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
	var rejected bool
	c.atomic(func() {
		current := c.one("SELECT u.password,u.email_verified_at,"+staffFlags+" FROM users u WHERE u.id=$1 FOR UPDATE", u["id"])
		require(current["password"] == hash, 401, "دوباره وارد شوید")
		if current["privileged"] == true {
			require(!c.api, 403, "ورود کارکنان فقط از وب‌سایت امکان‌پذیر است")
			require(current["email_verified_at"] != nil, 403, "ایمیل را تأیید کنید")
			u["privileged"] = true
			factor := c.find("SELECT secret,last_step FROM staff_mfa WHERE user_id=$1 FOR UPDATE", u["id"])
			require(factor != nil, 403, "ورود دومرحله‌ای را با مدیر سرور تنظیم کنید")
			c.s.rate("staff-mfa/"+str(u["id"]), 6)
			step := verifyStep(c.s.openFactor(num(u["id"]), str(factor["secret"])), c.text("code", 6, false), num(factor["last_step"]))
			if step < 0 {
				c.recordLogin(u["id"], false)
				rejected = true
				return
			}
			c.exec("UPDATE staff_mfa SET last_step=$1 WHERE user_id=$2", step, u["id"])
		}
		out = c.sessionFor(u)
	})
	require(!rejected, 401, "کد ورود دومرحله‌ای معتبر نیست")
	return out
}
func logout(c *call) any {
	c.exec("DELETE FROM sessions WHERE digest=$1", c.session["digest"])
	if !c.api {
		return redirect("/")
	}
	return nil
}
func register(c *call) any {
	raw, ok := c.form["username"].(string)
	require(ok && usernameRE.MatchString(raw), 422, "نام کاربری باید ۳ تا ۳۰ نویسه و فقط شامل حروف انگلیسی، ارقام انگلیسی یا زیرخط باشد.")
	name := strings.ToLower(raw)
	email := c.email()
	pass := c.newPassword()
	phone := c.phone()
	var out any
	c.atomic(func() {
		require(c.find("SELECT id FROM users WHERE username=$1 OR email=$2", name, email) == nil, 422, "نام کاربری یا ایمیل در دسترس نیست")
		uid := c.insert("INSERT INTO users(username,name,email,password,phone,created_at,updated_at) VALUES($1,$2,$3,$4,$5,$6,$7)", name, name, email, pass, phone, now(), now())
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
	c.exec("DELETE FROM mail_links WHERE user_id=$1 AND kind=$2", uid, kind)
	if c.s.Config.SendMail != nil {
		nonce := t
		t = c.s.deliveryToken(uid, kind, email, nonce)
		c.exec("INSERT INTO mail_links(digest,user_id,kind,email,expires,delivery_nonce,next_attempt) VALUES($1,$2,$3,$4,$5,$6,now())", digest(t), uid, kind, email, time.Now().Add(time.Hour), nonce)
		return
	}
	c.exec("INSERT INTO mail_links(digest,user_id,kind,email,expires) VALUES($1,$2,$3,$4,$5)", digest(t), uid, kind, email, time.Now().Add(time.Hour))
	link := c.s.accountLink(kind, email, t)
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
		u := c.one("SELECT email,email_verified_at FROM users WHERE id=$1", c.uid)
		if u["email_verified_at"] == nil {
			c.issueLink(c.uid, str(u["email"]), "verify")
		}
	})
	return nil
}
func recoverAccount(c *call) any {
	email := c.email()
	c.atomic(func() {
		if u := c.find("SELECT id FROM users WHERE lower(email)=lower($1)", email); u != nil {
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
	c.exec("UPDATE users SET password=$1,updated_at=$2 WHERE id=$3", hash, now(), uid)
	c.exec("DELETE FROM sessions WHERE user_id=$1", uid)
	c.exec("DELETE FROM mail_links WHERE user_id=$1", uid)
}
func updateAccount(c *call) any {
	action := c.choice("action", "phone", "password", "email")
	p := c.text("current_password", 128, true)
	c.atomic(func() {
		c.lockUser(c.uid)
		u := c.one("SELECT password FROM users WHERE id=$1", c.uid)
		require(matches(str(u["password"]), p), 403, "رمز فعلی نادرست است")
		switch action {
		case "phone":
			_, ok := c.form["phone"]
			require(ok, 422, "phone")
			c.exec("UPDATE users SET phone=$1 WHERE id=$2", c.phone(), c.uid)
		case "password":
			c.replacePassword(c.uid, c.newPassword())
		case "email":
			email := c.email()
			require(email != c.user["email"], 422, "ایمیل جدید با نشانی فعلی یکسان است")
			require(c.find("SELECT id FROM users WHERE email=$1 AND id<>$2", email, c.uid) == nil, 422, "email")
			c.exec("UPDATE users SET pending_email=$1 WHERE id=$2", email, c.uid)
			c.issueLink(c.uid, email, "email")
		}
	})
	return nil
}
func (c *call) consumeLink(t, kind string, fn func(Row)) {
	require(len(t) == 64, 422, "پیوند نامعتبر است")
	c.atomic(func() {
		link := c.find("SELECT user_id FROM mail_links WHERE digest=$1 AND kind=$2", digest(t), kind)
		require(link != nil, 422, "پیوند نامعتبر است")
		c.lockUser(num(link["user_id"]))
		r := c.find("SELECT email,user_id FROM mail_links WHERE digest=$1 AND kind=$2 AND expires>now()", digest(t), kind)
		require(r != nil, 422, "پیوند منقضی شده است")
		res := c.exec("DELETE FROM mail_links WHERE digest=$1", digest(t))
		n, e := res.RowsAffected()
		check(e)
		require(n == 1, 422, "پیوند مصرف شده است")
		fn(r)
	})
}
func emailChangePage(c *call) any {
	t := c.r.PathValue("token")
	require(len(t) == 64, 422, "پیوند نامعتبر است")
	link := c.find("SELECT user_id FROM mail_links WHERE digest=$1 AND kind='email' AND expires>now()", digest(t))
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
		u := c.one("SELECT email,pending_email FROM users WHERE id=$1", uid)
		if kind == "email" {
			require(u["pending_email"] == link["email"], 422, "ایمیل نامعتبر")
			c.exec("UPDATE users SET email=$1,pending_email=NULL,email_verified_at=$2 WHERE id=$3", link["email"], now(), uid)
		} else {
			require(u["email"] == link["email"], 422, "ایمیل نامعتبر")
			c.exec("UPDATE users SET email_verified_at=$1 WHERE id=$2", now(), uid)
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
		require(link["email"] == email && c.find("SELECT id FROM users WHERE id=$1 AND email=$2", link["user_id"], email) != nil, 422, "پیوند نامعتبر")
		c.replacePassword(num(link["user_id"]), h)
	})
	return redirect("/login")
}
