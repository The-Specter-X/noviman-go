package noviman

import (
	"net/http"
	"net/mail"
	"regexp"
	"strings"
)

var usernameRE = regexp.MustCompile("^[A-Za-z0-9_]{3,30}$")
var phoneRE = regexp.MustCompile("^\\+98[0-9]{10}$")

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
		return Row{"id": u["id"], "account_key": u["account_key"], "username": u["username"], "token": c.newSession(u["id"], "device", 30)}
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
	u := c.find("SELECT id,account_key::text AS account_key,username,password FROM users WHERE lower(username)=$1 OR lower(email)=$2", name, name)
	hash := str(u["password"])
	valid := matches(hash, p)
	if u != nil && !valid {
		c.recordLogin(u["id"], false)
	}
	require(u != nil && valid, 401, "مشخصات ورود نادرست است")
	var out any
	var rejected bool
	c.atomic(func() {
		current := c.one("SELECT u.password,"+staffFlags+" FROM users u WHERE u.id=$1 FOR UPDATE", u["id"])
		require(current["password"] == hash, 401, "دوباره وارد شوید")
		if current["privileged"] == true {
			require(!c.api, 403, "ورود کارکنان فقط از وب‌سایت امکان‌پذیر است")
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
		c.expireBrowserSession()
		return redirect("/")
	}
	return nil
}
func (c *call) expireBrowserSession() {
	http.SetCookie(c.w, &http.Cookie{Name: "noviman_session", Path: "/", HttpOnly: true, Secure: c.s.Config.Production || c.r.TLS != nil, SameSite: http.SameSiteLaxMode, MaxAge: -1})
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
	return Row{"id": c.uid, "account_key": c.user["account_key"], "username": c.user["username"], "email": c.user["email"], "phone": c.user["phone"], "balance": c.balance()}
}
func (c *call) replacePassword(uid int64, hash string) {
	c.exec("UPDATE users SET password=$1,updated_at=$2 WHERE id=$3", hash, now(), uid)
	c.exec("DELETE FROM sessions WHERE user_id=$1", uid)
}
func updateAccount(c *call) any {
	action := c.choice("action", "phone", "password", "email", "revoke_others")
	p := c.text("current_password", 128, true)
	// Avoid holding a row lock or a pooled connection during Argon2.
	hash := str(c.one("SELECT password FROM users WHERE id=$1", c.uid)["password"])
	require(matches(hash, p), 403, "رمز فعلی نادرست است")
	var replacement string
	if action == "password" {
		replacement = c.newPassword()
	}
	c.atomic(func() {
		u := c.one("SELECT password FROM users WHERE id=$1 FOR UPDATE", c.uid)
		require(u["password"] == hash && c.find("SELECT 1 FROM sessions WHERE digest=$1 AND user_id=$2 AND expires>now()", c.session["digest"], c.uid) != nil, 401, "دوباره وارد شوید")
		switch action {
		case "phone":
			_, ok := c.form["phone"]
			require(ok, 422, "phone")
			c.exec("UPDATE users SET phone=$1 WHERE id=$2", c.phone(), c.uid)
		case "password":
			c.replacePassword(c.uid, replacement)
		case "revoke_others":
			c.exec("DELETE FROM sessions WHERE user_id=$1 AND digest<>$2", c.uid, c.session["digest"])
		case "email":
			email := c.email()
			require(email != c.user["email"], 422, "ایمیل جدید با نشانی فعلی یکسان است")
			require(c.find("SELECT id FROM users WHERE email=$1 AND id<>$2", email, c.uid) == nil, 422, "email")
			c.exec("UPDATE users SET email=$1,updated_at=now() WHERE id=$2", email, c.uid)
		}
	})
	if !c.api {
		if action == "password" {
			c.expireBrowserSession()
			return redirect("/login")
		}
		if action == "revoke_others" {
			return redirect("/account?revoked=1")
		}
	}
	return nil
}
