package noviman

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// A destructive decision needs a new code even in an authenticated session.
// Reuse the sign-in replay counter so a code cannot authorize both actions.
func purgeSeries(c *call) any {
	id := c.id()
	slug := c.text("confirm", 100, true)
	version := c.int("version", 0, 1<<60)
	reason := c.text("reason", 500, true)
	password := c.text("current_password", 128, true)
	code := c.text("code", 6, true)
	c.s.rate("staff-mfa/"+str(c.uid), 6)
	c.atomic(func() {
		admin := c.one("SELECT password FROM users WHERE id=$1 AND role='admin' AND email_verified_at IS NOT NULL FOR UPDATE", c.uid)
		require(matches(str(admin["password"]), password), 403, "رمز فعلی نادرست است")
		n := c.one("SELECT visibility,slug,moderation_version FROM novels WHERE id=$1 FOR UPDATE", id)
		require(n["visibility"] == "deleted" && num(n["moderation_version"]) == version, 409, "اثر باید در وضعیت حذف‌شده باشد. صفحه را تازه کنید.")
		require(n["slug"] == slug, 422, "شناسهٔ اثر درست نیست")
		factor := c.one("SELECT secret,last_step FROM staff_mfa WHERE user_id=$1 FOR UPDATE", c.uid)
		step := verifyStep(c.s.openFactor(c.uid, str(factor["secret"])), code, num(factor["last_step"]))
		require(step >= 0, 403, "کد تازهٔ رمزساز را وارد کنید")
		c.exec("UPDATE staff_mfa SET last_step=$1 WHERE user_id=$2", step, c.uid)
		c.exec("SELECT purge_deleted_series($1,$2,$3,$4,$5)", id, c.uid, c.session["digest"], version, slug)
		audit(c.queries, c.uid, "series.purge", id, Row{"reason": reason, "version": version})
	})
	return redirect("/staff/series?state=deleted")
}

func removedHistory(c *call) any {
	return c.page(`WITH mine AS (
    SELECT translation_id FROM entitlements WHERE user_id=$1
    UNION SELECT translation_id FROM reading_progress WHERE user_id=$1
    UNION SELECT translation_id FROM read_visits WHERE user_id=$1
 )
 SELECT r.novel_title,r.number,r.team,r.removed_at,e.created_at AS purchased,
   p.percent,p.opened_at, (SELECT max(v.created_at) FROM read_visits v
       WHERE v.user_id=$1 AND v.translation_id=r.id) AS visited
 FROM mine JOIN translation_records r ON r.id=mine.translation_id
 LEFT JOIN entitlements e ON e.user_id=$1 AND e.translation_id=r.id
 LEFT JOIN reading_progress p ON p.user_id=$1 AND p.translation_id=r.id
 WHERE r.removed_at IS NOT NULL ORDER BY r.removed_at DESC,r.id`, []any{c.uid}, 40)
}

// Only remove generated media inside its designated subtree. The server never
// walks or removes a directory supplied by a user or by an imported manifest.
func (s *Store) removeMedia(area, name string) error {
	if !filepath.IsLocal(name) || filepath.Clean(name) != name || filepath.Ext(name) != ".webp" ||
		!(area == "private" && (strings.HasPrefix(name, "comics/") || strings.HasPrefix(name, "mobile-demo/")) ||
			area == "public" && strings.HasPrefix(name, "comments/")) {
		return errors.New("invalid media removal path")
	}
	root, err := os.OpenRoot(filepath.Join(s.Config.DataDir, area))
	if err != nil {
		return err
	}
	defer root.Close()
	return root.Remove(name)
}

// Files have immutable generated names. If a file is still shared, the last
// reference's purge will enqueue it again. A crash after unlink is harmless.
func (s *Store) CleanRemovedMedia(ctx context.Context) (err error) {
	defer commandError(&err)
	s.transaction(ctx, func(q queries) {
		for _, row := range q.rows("SELECT area,filename FROM media_removals WHERE next_attempt<=now() ORDER BY next_attempt LIMIT 128 FOR UPDATE SKIP LOCKED") {
			area, name := str(row["area"]), str(row["filename"])
			lookup := "SELECT 1 FROM comic_segments WHERE file=$1 LIMIT 1"
			if area == "public" {
				lookup = "SELECT 1 FROM comments WHERE image=$1 LIMIT 1"
			}
			if q.find(lookup, name) == nil {
				if e := s.removeMedia(area, name); e != nil && !errors.Is(e, os.ErrNotExist) {
					q.exec("UPDATE media_removals SET attempts=attempts+1,next_attempt=now()+interval '5 minutes' WHERE area=$1 AND filename=$2", area, name)
					err = errors.New("media cleanup pending, check media_removals and storage permissions")
					continue
				}
			}
			q.exec("DELETE FROM media_removals WHERE area=$1 AND filename=$2", area, name)
		}
	})
	return err
}
