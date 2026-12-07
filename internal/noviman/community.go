package noviman

import (
	"os"
	"path/filepath"
	"strings"
	"time"
)

const commentFields = "SELECT co.id,co.user_id,co.novel_id,co.translation_id,co.parent_id,co.kind,u.username AS author,co.body,co.spoiler,co.image,(SELECT COUNT(*) FROM comment_votes WHERE comment_id=co.id AND value=1) AS likes,(SELECT COUNT(*) FROM comment_votes WHERE comment_id=co.id AND value=-1) AS dislikes,(SELECT COUNT(*) FROM comments WHERE parent_id=co.id AND hidden_at IS NULL) AS replies FROM comments co JOIN users u ON u.id=co.user_id JOIN novels n ON n.id=co.novel_id WHERE "
const visibleComment = publicNovel + " AND co.hidden_at IS NULL AND (co.parent_id IS NULL OR EXISTS(SELECT 1 FROM comments parent WHERE parent.id=co.parent_id AND parent.hidden_at IS NULL)) AND (co.translation_id IS NULL OR EXISTS(SELECT 1 FROM translations t JOIN chapters ch ON ch.id=t.chapter_id WHERE t.id=co.translation_id AND ch.novel_id=co.novel_id AND " + published + "))"

func (c *call) comment(id any) Row {
	r := c.one(commentFields+visibleComment+" AND co.id=?", id)
	if r["translation_id"] != nil {
		c.admission(num(r["translation_id"]))
	}
	return r
}
func (c *call) discussionTranslation(novel int64, id any) Row {
	r := c.admission(integer(id, "translation", 1, 1<<60))
	require(num(r["novel_id"]) == novel, 404, "یافت نشد")
	return r
}
func (c *call) presentComments(rows []Row) {
	for _, r := range rows {
		r["spoiler"] = flag(r["spoiler"])
		if r["image"] != nil {
			prefix := "/storage/"
			if c.api && r["translation_id"] != nil {
				prefix = "/api/v1/media/"
			}
			r["image"] = prefix + str(r["image"])
		}
	}
}
func discussion(c *call) any {
	n := c.id()
	c.one("SELECT id FROM novels WHERE id=? AND published_at<=CURRENT_TIMESTAMP", n)
	args := []any{n}
	scope := " AND co.translation_id IS NULL"
	typ := "novel"
	target := n
	q := c.r.URL.Query()
	if t := q.Get("translation"); t != "" {
		translation := c.discussionTranslation(n, t)
		scope = " AND co.translation_id=?"
		args = append(args, t)
		typ = "chapter"
		target = num(translation["chapter_id"])
	}
	kind := "comment"
	if typ == "novel" && q.Get("tab") == "reviews" {
		kind = "review"
	}
	args = append(args, kind)
	order := map[string]string{"old": "co.created_at,co.id", "new": "co.created_at DESC,co.id DESC"}[q.Get("discussion")]
	if order == "" {
		order = "likes DESC,co.created_at DESC,co.id DESC"
	}
	p := c.page(commentFields+visibleComment+" AND co.novel_id=?"+scope+" AND co.kind=? AND co.parent_id IS NULL ORDER BY "+order, args, 20)
	c.presentComments(p["data"].([]Row))
	c.reactionSummary(typ, map[int64]Row{target: p})
	p["emoji"] = emoji
	p["type"] = typ
	p["target"] = target
	return p
}
func replies(c *call) any {
	root := c.comment(c.id())
	p := c.page(commentFields+visibleComment+" AND co.parent_id=? ORDER BY co.created_at,co.id", []any{c.id()}, 20)
	c.presentComments(p["data"].([]Row))
	if !c.api {
		c.presentComments([]Row{root})
		p["root"] = root
		p["novelSlug"] = c.one("SELECT slug FROM novels WHERE id=?", root["novel_id"])["slug"]
	}
	return p
}
func rateNovel(c *call) any {
	score := c.int("score", 1, 10)
	id := c.id()
	c.one("SELECT id FROM novels WHERE id=? AND published_at<=CURRENT_TIMESTAMP", id)
	c.atomic(func() {
		c.lockUser(c.uid)
		if c.find("SELECT id FROM ratings WHERE user_id=? AND novel_id=?", c.uid, id) == nil {
			c.exec("INSERT INTO ratings(user_id,novel_id,score,created_at,updated_at) VALUES(?,?,?,?,?)", c.uid, id, score, now(), now())
		} else {
			c.exec("UPDATE ratings SET score=?,updated_at=? WHERE user_id=? AND novel_id=?", score, now(), c.uid, id)
		}
	})
	return nil
}
func (c *call) reactionSummary(typ string, targets map[int64]Row) {
	if len(targets) == 0 {
		return
	}
	args := []any{c.uid, typ}
	for id, row := range targets {
		args = append(args, id)
		row["reactions"] = Row{}
		row["my_reaction"] = nil
	}
	for _, r := range c.rows("SELECT target_id,emoji,COUNT(*) AS total,MAX(CASE WHEN user_id=? THEN 1 ELSE 0 END) AS mine FROM reactions WHERE target_type=? AND target_id IN ("+marks(len(targets))+") GROUP BY target_id,emoji", args...) {
		row := targets[num(r["target_id"])]
		row["reactions"].(Row)[str(r["emoji"])] = r["total"]
		if flag(r["mine"]) {
			row["my_reaction"] = r["emoji"]
		}
	}
}
func react(c *call) any {
	typ := c.choice("type", "novel", "chapter", "post")
	target := c.int("target", 1, 1<<60)
	setting := c.r.Method == "PUT"
	e := c.text("emoji", 16, !setting)
	_, supplied := c.form["emoji"]
	require(supplied && (emoji[e] != "" || setting && e == ""), 422, "emoji")
	if typ == "novel" {
		c.one("SELECT id FROM novels WHERE id=? AND published_at<=CURRENT_TIMESTAMP", target)
	} else if typ == "post" {
		c.one("SELECT id FROM go_group_posts WHERE id=?", target)
	} else {
		if v := c.form["translation_id"]; v != nil {
			t := c.admission(integer(v, "translation_id", 1, 1<<60))
			require(num(t["chapter_id"]) == target, 422, "target")
		} else {
			// Older clients send only a chapter ID for the shared chapter reaction.
			c.one("SELECT ch.id"+variants+" AND ch.id=? AND (t.coin_price=0 OR EXISTS(SELECT 1 FROM entitlements e WHERE e.translation_id=t.id AND e.user_id=?)) LIMIT 1", target, c.uid)
		}
	}
	c.atomic(func() {
		c.lockUser(c.uid)
		r := c.find("SELECT id,emoji FROM reactions WHERE user_id=? AND target_type=? AND target_id=?", c.uid, typ, target)
		if r == nil && e != "" {
			c.exec("INSERT INTO reactions(user_id,target_type,target_id,emoji,created_at,updated_at) VALUES(?,?,?,?,?,?)", c.uid, typ, target, e, now(), now())
		} else if r != nil && (e == "" || !setting && r["emoji"] == e) {
			c.exec("DELETE FROM reactions WHERE id=?", r["id"])
		} else if r != nil && r["emoji"] != e {
			c.exec("UPDATE reactions SET emoji=?,updated_at=? WHERE id=?", e, now(), r["id"])
		}
	})
	if setting {
		result := Row{}
		c.reactionSummary(typ, map[int64]Row{target: result})
		return result
	}
	return nil
}
func postComment(c *call) any {
	n := c.id()
	kind := c.choice("kind", "review", "comment")
	limit := 5000
	if kind == "review" {
		limit = 10000
	}
	body := c.text("body", limit, false)
	spoiler := false
	if c.form["spoiler"] != nil {
		spoiler = c.boolean("spoiler")
	}
	img := c.uploadImage()
	committed := false
	defer func() {
		if !committed {
			c.removeImage(img)
		}
	}()
	require(body != "" || img != "", 422, "body")
	var old string
	c.atomic(func() {
		c.lockUser(c.uid)
		c.one("SELECT id FROM novels WHERE id=? AND published_at<=CURRENT_TIMESTAMP", n)
		var translation, parent any
		if v := c.form["translation_id"]; str(v) != "" {
			translation = c.discussionTranslation(n, v)["id"]
		}
		if v := c.form["parent_id"]; str(v) != "" {
			r := c.comment(v)
			require(num(r["novel_id"]) == n && str(r["translation_id"]) == str(translation), 422, "parent_id")
			parent = r["parent_id"]
			if parent == nil {
				parent = r["id"]
			}
		}
		if img != "" {
			r := c.one("SELECT COUNT(*) AS total FROM comments WHERE user_id=? AND image IS NOT NULL AND created_at>=?", c.uid, time.Now().UTC().Add(-24*time.Hour).Format(time.DateTime))
			require(num(r["total"]) < 20, 429, "سهمیهٔ تصویر تکمیل شد")
		}
		var author any
		if kind == "review" {
			require(parent == nil && translation == nil, 422, "review")
			author = c.uid
			r := c.find("SELECT id,image,hidden_at FROM comments WHERE review_author_id=? AND novel_id=?", author, n)
			if r != nil {
				require(r["hidden_at"] == nil, 403, "نقد در حال بررسی است")
				old = str(r["image"])
				c.exec("UPDATE comments SET body=?,spoiler=?,image=?,updated_at=? WHERE id=?", body, spoiler, nullable(img), now(), r["id"])
				return
			}
		}
		c.exec("INSERT INTO comments(user_id,novel_id,translation_id,parent_id,review_author_id,kind,body,spoiler,image,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,?)", c.uid, n, translation, parent, author, kind, body, spoiler, nullable(img), now(), now())
	})
	committed = true
	c.removeImage(old)
	return nil
}
func (c *call) removeImage(name string) {
	if filepath.IsLocal(name) && strings.HasPrefix(name, "comments/") {
		_ = os.Remove(filepath.Join(c.s.Config.DataDir, "public", name))
	}
}
func vote(c *call) any {
	v := c.int("value", -1, 1)
	require(v != 0, 422, "value")
	co := c.comment(c.id())
	require(num(co["user_id"]) != c.uid, 403, "رأی به دیدگاه خود مجاز نیست")
	c.atomic(func() {
		c.lockUser(c.uid)
		r := c.find("SELECT id,value FROM comment_votes WHERE user_id=? AND comment_id=?", c.uid, c.id())
		if r == nil {
			c.exec("INSERT INTO comment_votes(user_id,comment_id,value,created_at,updated_at) VALUES(?,?,?,?,?)", c.uid, c.id(), v, now(), now())
		} else if num(r["value"]) == v {
			c.exec("DELETE FROM comment_votes WHERE id=?", r["id"])
		} else {
			c.exec("UPDATE comment_votes SET value=?,updated_at=? WHERE id=?", v, now(), r["id"])
		}
	})
	return nil
}
func report(c *call) any {
	reason := c.text("reason", 500, true)
	c.comment(c.id())
	c.atomic(func() {
		c.lockUser(c.uid)
		r := c.find("SELECT id FROM reports WHERE user_id=? AND comment_id=?", c.uid, c.id())
		if r == nil {
			c.exec("INSERT INTO reports(user_id,comment_id,reason,created_at,updated_at) VALUES(?,?,?,?,?)", c.uid, c.id(), reason, now(), now())
		} else {
			c.exec("UPDATE reports SET reason=?,resolved_at=NULL,updated_at=? WHERE id=?", reason, now(), r["id"])
		}
	})
	return nil
}
func removeComment(c *call) any {
	r := c.comment(c.id())
	require(num(r["user_id"]) == c.uid || c.user["role"] == "admin", 403, "دسترسی مجاز نیست")
	c.exec("UPDATE comments SET body=?,image=NULL,updated_at=? WHERE id=?", "این دیدگاه حذف شده است.", now(), c.id())
	c.removeImage(str(r["image"]))
	return nil
}
