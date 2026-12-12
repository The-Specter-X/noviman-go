package noviman

import "unicode/utf8"

func reportSeries(c *call) any {
	reason := c.text("reason", 500, true)
	novel := c.one("SELECT slug FROM published_novels WHERE id=$1", c.id())
	c.exec(`INSERT INTO reports(user_id,novel_id,reason) VALUES($1,$2,$3)
 ON CONFLICT(user_id,novel_id) DO UPDATE SET reason=excluded.reason,resolved_at=NULL,updated_at=now()`, c.uid, c.id(), reason)
	if !c.api {
		return redirect(novelURL(novel) + "?reported=1")
	}
	return nil
}

func commentQueue(c *call) any {
	if c.r.URL.Query().Get("state") == "hidden" {
		p := c.page(`SELECT co.id AS comment_id, co.body, co.image, u.username, n.title
   FROM comments co JOIN users u ON u.id=co.user_id JOIN novels n ON n.id=co.novel_id
   WHERE co.hidden_at IS NOT NULL ORDER BY co.hidden_at DESC,co.id`, nil, 30)
		p["hidden"] = true
		return p
	}
	return c.page(`SELECT r.id,r.reason,r.comment_id,co.body,co.image,u.username,n.title
 FROM reports r JOIN comments co ON co.id=r.comment_id JOIN users u ON u.id=co.user_id
 JOIN novels n ON n.id=co.novel_id WHERE r.resolved_at IS NULL ORDER BY r.id`, nil, 30)
}

func reviewImage(c *call) any {
	row := c.one("SELECT image FROM comments WHERE id=$1 AND image IS NOT NULL AND (hidden_at IS NOT NULL OR EXISTS(SELECT 1 FROM reports r WHERE r.comment_id=comments.id AND r.resolved_at IS NULL))", c.id())
	return c.media("public", str(row["image"]))
}

func setHidden(c *call, id int64, hide bool) {
	r := c.find("UPDATE comments SET hidden_at=CASE WHEN $1 THEN now() ELSE NULL END, updated_at=now() WHERE id=$2 AND (hidden_at IS NULL)=$1 RETURNING id", hide, id)
	require(r != nil, 409, "وضعیت دیدگاه تغییر کرده است")
	action := "comment.restore"
	if hide {
		action = "comment.hide"
		c.exec("UPDATE reports SET resolved_at=now() WHERE comment_id=$1 AND resolved_at IS NULL", id)
	}
	audit(c.queries, c.uid, action, id, nil)
}

func moderateComment(c *call) any {
	hide := c.choice("action", "hide", "restore") == "hide"
	c.atomic(func() { setHidden(c, c.id(), hide) })
	if !hide {
		return redirect("/staff/comments?state=hidden")
	}
	return nil
}

func moderate(c *call) any {
	action := c.choice("action", "hide", "dismiss")
	c.atomic(func() {
		if action == "hide" {
			// Lock the comment before its reports to serialize concurrent reviews.
			r := c.one("SELECT co.id FROM comments co JOIN reports r ON r.comment_id=co.id WHERE r.id=$1 AND r.resolved_at IS NULL FOR UPDATE OF co", c.id())
			c.one("SELECT id FROM reports WHERE id=$1 AND resolved_at IS NULL FOR UPDATE", c.id())
			setHidden(c, num(r["id"]), true)
		} else {
			c.one("UPDATE reports SET resolved_at=now() WHERE id=$1 AND comment_id IS NOT NULL AND resolved_at IS NULL RETURNING id", c.id())
		}
		audit(c.queries, c.uid, "report."+action, c.id(), nil)
	})
	return redirect("/staff/comments")
}

func seriesQueue(c *call) any {
	opt := c.r.URL.Query()
	search := normalize(opt.Get("q"))
	require(utf8.RuneCountInString(search) <= 120, 422, "جست‌وجو طولانی است")
	state := opt.Get("state")
	var args []any
	sql := "SELECT n.id,n.title,n.slug,n.visibility,n.format,n.moderation_version,(SELECT count(*) FROM reports r WHERE r.novel_id=n.id AND resolved_at IS NULL) AS cases FROM novels n WHERE true"
	if search != "" {
		sql += " AND (n.search_text LIKE " + bind(&args, searchPattern(search)) + " ESCAPE '!' OR n.slug=" + bind(&args, search) + ")"
	}
	switch state {
	case "":
	case "reported":
		sql += " AND EXISTS(SELECT 1 FROM reports r WHERE r.novel_id=n.id AND resolved_at IS NULL)"
	case "suspended", "deleted", "active":
		sql += " AND n.visibility=" + bind(&args, state)
	default:
		panic(failure{422, "وضعیت نامعتبر"})
	}
	p := c.page(sql+" ORDER BY n.id DESC", args, 24)
	p["genres"] = c.rows("SELECT id,name FROM genres ORDER BY name")
	p["search"], p["state"] = search, state
	return p
}
func seriesReview(c *call) any {
	n := c.one("SELECT id,title,slug,synopsis,visibility,moderation_version FROM novels WHERE id=$1", c.id())
	p := Row{"novel": n}
	if n["visibility"] != "deleted" {
		if c.r.URL.Query().Get("tab") == "chapters" {
			p = c.page("SELECT t.id,ch.number,t.title,g.name"+variantJoins+" WHERE n.id=$1 AND "+published+" ORDER BY ch.number,t.id", []any{c.id()}, 40)
			p["chapters"] = true
		} else {
			p = c.page("SELECT id,reason,created_at FROM reports WHERE novel_id=$1 AND resolved_at IS NULL ORDER BY id", []any{c.id()}, 30)
		}
		p["novel"] = n
	}
	return p
}
func reviewTranslation(c *call) any {
	t := c.one("SELECT t.id,t.title,ch.novel_id,ch.number"+variantJoins+" WHERE n.visibility IN ('active','suspended') AND "+published+" AND t.id=$1", c.id())
	return Row{"translation": t, "content": content(c)}
}
func seriesDecision(c *call) any {
	var target any
	c.atomic(func() {
		report := c.one("UPDATE reports SET resolved_at=now() WHERE id=$1 AND novel_id IS NOT NULL AND resolved_at IS NULL RETURNING novel_id", c.id())
		target = report["novel_id"]
		audit(c.queries, c.uid, "series.dismiss", c.id(), Row{"novel_id": target})
	})
	return redirect("/staff/series/" + str(target))
}

// Deletion is a tombstone. Restoring a tombstone returns it to review, never
// straight to publication. Locking the novel also coordinates uploads and sales.
func setVisibility(c *call) any {
	action := c.choice("action", "suspend", "activate", "delete", "restore")
	reason := c.text("reason", 500, true)
	version := c.int("version", 0, 1<<60)
	id := c.id()
	c.atomic(func() {
		n := c.one("SELECT visibility,moderation_version,slug FROM novels WHERE id=$1 FOR UPDATE", id)
		require(num(n["moderation_version"]) == version, 409, "وضعیت تغییر کرده است. صفحه را تازه کنید.")
		from := str(n["visibility"])
		var to string
		switch action {
		case "suspend":
			require(from == "active", 409, "این اثر فعال نیست")
			to = "suspended"
		case "activate":
			require(from == "suspended", 409, "این اثر در تعلیق نیست")
			to = "active"
		case "delete":
			require(from == "suspended", 409, "ابتدا اثر را تعلیق کنید")
			require(c.text("confirm", 100, true) == n["slug"], 422, "شناسهٔ اثر درست نیست")
			to = "deleted"
		case "restore":
			require(c.can("admin"), 403, "فقط مدیر می‌تواند اثر حذف‌شده را برگرداند")
			require(from == "deleted", 409, "اثر حذف نشده است")
			to = "suspended"
		}
		c.exec("UPDATE novels SET visibility=$1,moderation_version=moderation_version+1,updated_at=now() WHERE id=$2", to, id)
		if to == "deleted" {
			c.exec("UPDATE reports SET resolved_at=now() WHERE novel_id=$1 AND resolved_at IS NULL", id)
		}
		audit(c.queries, c.uid, "series."+action, id, Row{"from": from, "to": to, "reason": reason})
	})
	return redirect("/staff/series/" + str(id))
}
