package noviman

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/subtle"
	"encoding/base32"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"time"
)

const staffFlags = `u.role='admin' OR EXISTS(SELECT 1 FROM staff_roles sr WHERE sr.user_id=u.id) AS privileged`

func (c *call) staffReader() bool {
	return !c.api && c.user["privileged"] == true && c.user["email_verified_at"] != nil
}

func (c *call) can(role string) bool {
	return c.staffReader() && (c.user["role"] == "admin" || c.user[role] == true)
}

func changeStaff(c *call) any {
	id := c.id()
	require(id != c.uid, 403, "دسترسی خود را نمی‌توانید تغییر دهید")
	var roles []string
	for _, role := range []string{"comments", "series", "tickets"} {
		if c.form[role] != nil && c.boolean(role) {
			roles = append(roles, role)
		}
	}
	c.atomic(func() {
		target := c.one("SELECT role,email_verified_at FROM users WHERE id=$1 FOR UPDATE", id)
		require(target["role"] != "admin", 403, "دسترسی مدیر اصلی از این صفحه تغییر نمی‌کند")
		if len(roles) > 0 {
			require(target["email_verified_at"] != nil && c.find("SELECT 1 FROM staff_mfa WHERE user_id=$1", id) != nil, 422, "ابتدا ایمیل و ورود دومرحله‌ای را تأیید کنید")
		}
		c.exec("DELETE FROM staff_roles WHERE user_id=$1", id)
		for _, role := range roles {
			c.exec("INSERT INTO staff_roles(user_id,role) VALUES($1,$2)", id, role)
		}
		c.exec("DELETE FROM sessions WHERE user_id=$1", id)
		c.exec("DELETE FROM mail_links WHERE user_id=$1", id)
		audit(c.queries, c.uid, "staff.roles", id, Row{"roles": roles})
	})
	return redirect("/admin/users/" + str(id))
}

// Each secret is bound to its account. The wrapping key lives outside PostgreSQL.
func (s *Store) factorCipher() cipher.AEAD {
	require(len(s.Config.MFAKey) == 32, 503, "کلید ورود دومرحله‌ای روی سرور تنظیم نشده است")
	block, err := aes.NewCipher(s.Config.MFAKey)
	check(err)
	aead, err := cipher.NewGCMWithRandomNonce(block)
	check(err)
	return aead
}
func (s *Store) newFactor(id int64) (string, string) {
	secret := make([]byte, 20)
	_, err := rand.Read(secret)
	check(err)
	sealed := s.factorCipher().Seal(nil, nil, secret, []byte(str(id)))
	return base32.StdEncoding.EncodeToString(secret), base64.RawStdEncoding.EncodeToString(sealed)
}
func (s *Store) openFactor(id int64, encrypted string) []byte {
	b, err := base64.RawStdEncoding.DecodeString(encrypted)
	check(err)
	raw, err := s.factorCipher().Open(nil, nil, b, []byte(str(id)))
	check(err)
	return raw
}

// RFC 6238, six digits, 30-second period, compatible with standard authenticator apps.
func totp(secret []byte, step int64) string {
	h := hmac.New(sha1.New, secret)
	h.Write(binary.BigEndian.AppendUint64(nil, uint64(step)))
	sum := h.Sum(nil)
	offset := sum[len(sum)-1] & 15
	number := binary.BigEndian.Uint32(sum[offset:]) & 0x7fffffff
	return fmt.Sprintf("%06d", number%1000000)
}

func verifyStep(secret []byte, code string, last int64) int64 {
	current := time.Now().Unix() / 30
	for _, step := range []int64{current, current - 1, current + 1} {
		if step > last && subtle.ConstantTimeCompare([]byte(totp(secret, step)), []byte(code)) == 1 {
			return step
		}
	}
	return -1
}

// Enrollment is authenticated and expires with the requesting browser session.
// Activating a factor alone never assigns a role.
func enrollStaff(c *call) any {
	require(!c.staffReader(), 403, "برای بازنشانی با مدیر سرور تماس بگیرید")
	var result any
	c.atomic(func() {
		c.lockUser(c.uid)
		require(c.find("SELECT 1 FROM staff_mfa WHERE user_id=$1", c.uid) == nil, 409, "ورود دومرحله‌ای قبلاً تنظیم شده است")
		if c.choice("action", "begin", "confirm") == "begin" {
			u := c.one("SELECT password FROM users WHERE id=$1", c.uid)
			require(matches(str(u["password"]), c.text("current_password", 128, true)), 403, "رمز فعلی نادرست است")
			display, sealed := c.s.newFactor(c.uid)
			c.exec("UPDATE sessions SET enrollment=$1,enrollment_until=now()+interval '10 minutes' WHERE digest=$2", sealed, c.session["digest"])
			result = Row{"secret": display}
			return
		}
		pending := c.one("SELECT enrollment FROM sessions WHERE digest=$1 AND enrollment_until>now() FOR UPDATE", c.session["digest"])
		sealed := str(pending["enrollment"])
		step := verifyStep(c.s.openFactor(c.uid, sealed), c.text("code", 6, true), -1)
		require(step >= 0, 422, "کد تأیید نامعتبر است")
		c.exec("INSERT INTO staff_mfa(user_id,secret,last_step) VALUES($1,$2,$3)", c.uid, sealed, step)
		c.exec("UPDATE sessions SET enrollment=NULL,enrollment_until=NULL WHERE user_id=$1", c.uid)
		audit(c.queries, c.uid, "staff.enroll", c.uid, nil)
		result = redirect("/account")
	})
	return result
}

// Bootstrap requires a verified user and a previously confirmed authenticator.
func (s *Store) MakeAdmin(ctx context.Context, username string) (err error) {
	defer commandError(&err)
	s.transaction(ctx, func(q queries) {
		u := q.one("SELECT id FROM users WHERE username=$1 AND email_verified_at IS NOT NULL FOR UPDATE", username)
		id := u["id"]
		require(q.find("SELECT 1 FROM staff_mfa WHERE user_id=$1", id) != nil, 422, "enroll the authenticator on /account before granting admin")
		q.exec("UPDATE users SET role='admin' WHERE id=$1", id)
		q.exec("DELETE FROM sessions WHERE user_id=$1", id)
		q.exec("DELETE FROM mail_links WHERE user_id=$1", id)
		audit(q, nil, "staff.make_admin", id, nil)
	})
	return nil
}

// Rotation is available only to the local server operator. No reset URL or MFA
// seed is ever sent through the public account recovery flow.
func (s *Store) RotateStaffKey(ctx context.Context, username string) (display string, err error) {
	defer commandError(&err)
	s.transaction(ctx, func(q queries) {
		u := q.one("SELECT u.id,"+staffFlags+" FROM users u WHERE username=$1 AND email_verified_at IS NOT NULL FOR UPDATE", username)
		require(u["privileged"] == true, 403, "account has no staff access")
		id := num(u["id"])
		key, sealed := s.newFactor(id)
		q.exec("INSERT INTO staff_mfa(user_id,secret) VALUES($1,$2) ON CONFLICT(user_id) DO UPDATE SET secret=excluded.secret,last_step=-1", id, sealed)
		q.exec("DELETE FROM sessions WHERE user_id=$1", id)
		q.exec("DELETE FROM mail_links WHERE user_id=$1", id)
		audit(q, nil, "staff.rotate_factor", id, nil)
		display = key
	})
	return
}
