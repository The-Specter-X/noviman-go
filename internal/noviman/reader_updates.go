package noviman

import (
	"fmt"
	"math"

	"github.com/google/uuid"
)

func (c *call) readerPreferences() Row {
	row := c.find("SELECT auto_unlock,chapter_alerts,status_alerts,group_alerts,site_alerts FROM go_reader_settings WHERE user_id=?", c.uid)
	if row == nil {
		return Row{"auto_unlock": false, "chapter_alerts": true, "status_alerts": true, "group_alerts": true, "site_alerts": false}
	}
	for key, value := range row {
		row[key] = flag(value)
	}
	return row
}

func readerSettings(c *call) any {
	if c.r.Method == "GET" {
		return c.readerPreferences()
	}
	key := c.choice("key", "auto_unlock", "chapter_alerts", "status_alerts", "group_alerts", "site_alerts")
	value := c.boolean("value")
	var result Row
	c.atomic(func() {
		c.lockUser(c.uid)
		if c.find("SELECT user_id FROM go_reader_settings WHERE user_id=?", c.uid) == nil {
			c.exec("INSERT INTO go_reader_settings(user_id) VALUES(?)", c.uid)
		}
		c.exec("UPDATE go_reader_settings SET "+key+"=? WHERE user_id=?", value, c.uid)
		result = c.readerPreferences()
	})
	return result
}

func unlockCoins(c *call) any {
	id := c.id()
	if c.r.Method == "GET" {
		t := c.one("SELECT t.coin_price"+variants+" AND t.id=?", id)
		return Row{"translation": id, "price": t["coin_price"], "owned": c.find("SELECT id FROM entitlements WHERE user_id=? AND translation_id=?", c.uid, id) != nil, "balance": c.balance(), "auto_unlock": c.readerPreferences()["auto_unlock"]}
	}
	op, err := uuid.Parse(c.text("operation", 36, true))
	require(err == nil, 422, "operation")
	expected := c.int("price", 0, math.MaxInt32)
	automatic := c.boolean("automatic")
	var result Row
	c.atomic(func() {
		c.lockUser(c.uid)
		c.exec("UPDATE translations SET id=id WHERE id=?", id)
		t := c.one("SELECT t.id,t.title,t.coin_price,t.group_id,ch.novel_id,ch.number"+variants+" AND t.id=?", id)
		price, balance := num(t["coin_price"]), c.balance()
		result = Row{"translation": id, "price": price, "balance": balance}
		owned := c.find("SELECT id FROM entitlements WHERE user_id=? AND translation_id=?", c.uid, id) != nil
		if order := c.find("SELECT user_id,kind,item,state FROM mobile_orders WHERE id=?", op.String()); order != nil {
			require(num(order["user_id"]) == c.uid && order["kind"] == "unlock" && num(order["item"]) == id && order["state"] == "completed" && owned, 409, "operation")
		}
		if price == 0 || owned {
			result["state"] = "owned"
			return
		}
		if expected != price {
			result["state"] = "price_changed"
			return
		}
		if automatic {
			from := c.admission(c.int("from_translation", 1, 1<<60))
			next := c.find("SELECT ch.id,ch.number"+variants+" AND ch.novel_id=? AND ch.number>? ORDER BY ch.number LIMIT 1", from["novel_id"], from["number"])
			group := c.one("SELECT group_id FROM translations WHERE id=?", from["id"])
			if c.readerPreferences()["auto_unlock"] != true || t["novel_id"] != from["novel_id"] || t["number"] != next["number"] || t["group_id"] != group["group_id"] {
				result["state"] = "confirmation_required"
				return
			}
		}
		if balance < price {
			result["state"] = "insufficient"
			return
		}
		c.exec("INSERT INTO mobile_orders(id,user_id,kind,item,mode,coins,rials,state,created_at,updated_at) VALUES(?,?,'unlock',?,'coins',?,0,'completed',?,?)", op.String(), c.uid, id, price, now(), now())
		c.exec("INSERT INTO wallet_entries(user_id,coins,description,source,created_at,updated_at) VALUES(?,?,?,?,?,?)", c.uid, -price, "خرید ترجمه · "+str(t["title"]), op.String(), now(), now())
		c.exec("INSERT INTO entitlements(user_id,translation_id,source,created_at,updated_at) VALUES(?,?,?,?,?)", c.uid, id, op.String(), now(), now())
		result["state"] = "completed"
		result["balance"] = balance - price
	})
	return result
}

func (c *call) groupPublisher(id int64) bool {
	return c.uid != 0 && c.user["email_verified_at"] != nil && (c.user["role"] == "admin" ||
		c.find("SELECT user_id FROM group_user WHERE group_id=? AND user_id=? AND role='owner'", id, c.uid) != nil)
}

func groupPosts(c *call) any {
	id := c.id()
	g := c.one("SELECT id,name,slug FROM `groups` WHERE id=?", id)
	if c.r.Method == "GET" {
		query, args := "SELECT id,title,body,created_at FROM go_group_posts WHERE group_id=?", []any{id}
		if c.r.URL.Query().Has("post") {
			query += " AND id=?"
			args = append(args, c.int("post", 1, 1<<60))
		}
		p := c.page(query+" ORDER BY id DESC", args, 12)
		targets := map[int64]Row{}
		for _, row := range p["data"].([]Row) {
			targets[num(row["id"])] = row
		}
		c.reactionSummary("post", targets)
		p["emoji"], p["can_publish"], p["group"] = emoji, c.groupPublisher(id), g
		if !c.api {
			p["operation"] = uuid.NewString()
		}
		return p
	}
	op, err := uuid.Parse(c.text("operation", 36, true))
	require(err == nil, 422, "operation")
	title, body := c.text("title", 150, true), c.text("body", 3000, true)
	var post any
	c.atomic(func() {
		c.lockUser(c.uid)
		require(c.groupPublisher(id), 403, "انتشار برای این گروه مجاز نیست")
		if existing := c.find("SELECT id,title,body,group_id FROM go_group_posts WHERE author_id=? AND operation=?", c.uid, op.String()); existing != nil {
			require(num(existing["group_id"]) == id && existing["title"] == title && existing["body"] == body, 409, "operation")
			post = existing["id"]
			return
		}
		post = c.insert("INSERT INTO go_group_posts(group_id,author_id,operation,title,body,created_at) VALUES(?,?,?,?,?,?)", id, c.uid, op.String(), title, body, now())
		audit(c.queries, c.uid, "group.post", post, Row{"group_id": id})
		for _, follower := range c.rows("SELECT f.user_id FROM follows f LEFT JOIN go_reader_settings s ON s.user_id=f.user_id WHERE f.group_id=? AND COALESCE(s.group_alerts,1)=1", id) {
			notifyEvent(c.queries, follower["user_id"], "group:post:"+str(post), Row{"kind": "group_post", "group_id": id, "post_id": post, "title": str(g["name"]) + " · " + title, "url": "/translators/" + str(g["slug"]) + "/posts#post-" + str(post)})
		}
	})
	if !c.api {
		return redirect("/translators/" + str(g["slug"]) + "/posts#post-" + str(post))
	}
	return Row{"id": post}
}

func changeNovelStatus(c *call) any {
	id := c.id()
	state := c.choice("status", "ongoing", "hiatus", "completed")
	c.atomic(func() {
		c.exec("UPDATE novels SET id=id WHERE id=?", id)
		n := c.one("SELECT id,title,slug,status,published_at FROM novels WHERE id=?", id)
		if n["status"] == state {
			return
		}
		c.exec("UPDATE novels SET status=?,updated_at=? WHERE id=?", state, now(), id)
		audit(c.queries, c.uid, "novel.status", id, Row{"status": state})
		if c.find("SELECT id FROM novels WHERE id=? AND published_at<=CURRENT_TIMESTAMP", id) == nil {
			return
		}
		event := "novel:status:" + uuid.NewString()
		for _, b := range c.rows("SELECT b.user_id FROM bookmarks b LEFT JOIN go_reader_settings s ON s.user_id=b.user_id WHERE b.novel_id=? AND b.active=1 AND COALESCE(s.status_alerts,1)=1", id) {
			notifyEvent(c.queries, b["user_id"], event, Row{"kind": "status", "novel_id": id, "url": novelURL(n), "title": fmt.Sprintf("%v · %s", n["title"], statuses[state])})
		}
	})
	return redirect("/admin")
}
