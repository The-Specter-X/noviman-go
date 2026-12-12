package noviman

import (
	"fmt"
	"math"

	"github.com/google/uuid"
)

func (c *call) readerPreferences() Row {
	row := c.find("SELECT auto_unlock,chapter_alerts,status_alerts,group_alerts FROM reader_settings WHERE user_id=$1", c.uid)
	if row == nil {
		return Row{"auto_unlock": false, "chapter_alerts": true, "status_alerts": true, "group_alerts": true}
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
	key := c.choice("key", "auto_unlock", "chapter_alerts", "status_alerts", "group_alerts")
	value := c.boolean("value")
	var result Row
	c.atomic(func() {
		c.lockUser(c.uid)
		if c.find("SELECT user_id FROM reader_settings WHERE user_id=$1", c.uid) == nil {
			c.exec("INSERT INTO reader_settings(user_id) VALUES($1)", c.uid)
		}
		c.exec("UPDATE reader_settings SET "+key+"=$1 WHERE user_id=$2", value, c.uid)
		result = c.readerPreferences()
	})
	return result
}

func unlockCoins(c *call) any {
	id := c.id()
	if c.r.Method == "GET" {
		t := c.one("SELECT t.coin_price"+variants+" AND t.id=$1", id)
		return Row{"translation": id, "price": t["coin_price"], "owned": c.find("SELECT id FROM entitlements WHERE user_id=$1 AND translation_id=$2", c.uid, id) != nil, "balance": c.balance(), "auto_unlock": c.readerPreferences()["auto_unlock"]}
	}
	op, err := uuid.Parse(c.text("operation", 36, true))
	require(err == nil, 422, "operation")
	expected := c.int("price", 0, math.MaxInt32)
	automatic := c.boolean("automatic")
	var result Row
	c.atomic(func() {
		c.lockUser(c.uid)
		t := c.one("SELECT t.id,t.title,t.coin_price,t.group_id,ch.novel_id,ch.number"+variants+" AND t.id=$1 FOR SHARE OF n,t", id)
		price, balance := num(t["coin_price"]), c.balance()
		result = Row{"translation": id, "price": price, "balance": balance}
		owned := c.find("SELECT id FROM entitlements WHERE user_id=$1 AND translation_id=$2", c.uid, id) != nil
		if order := c.find("SELECT user_id,kind,item,state FROM orders WHERE id=$1", op.String()); order != nil {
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
			next := c.find("SELECT ch.id,ch.number"+variants+" AND ch.novel_id=$1 AND ch.number>$2 ORDER BY ch.number LIMIT 1", from["novel_id"], from["number"])
			group := c.one("SELECT group_id FROM translations WHERE id=$1", from["id"])
			if c.readerPreferences()["auto_unlock"] != true || t["novel_id"] != from["novel_id"] || t["number"] != next["number"] || t["group_id"] != group["group_id"] {
				result["state"] = "confirmation_required"
				return
			}
		}
		if balance < price {
			result["state"] = "insufficient"
			return
		}
		c.exec("INSERT INTO orders(id,user_id,kind,item,mode,coins,rials,state,created_at,updated_at) VALUES($1,$2,'unlock',$3,'coins',$4,0,'completed',$5,$6)", op.String(), c.uid, id, price, now(), now())
		c.exec("INSERT INTO wallet_entries(user_id,coins,description,source,created_at,updated_at) VALUES($1,$2,$3,$4,$5,$6)", c.uid, -price, "خرید ترجمه · "+str(t["title"]), op.String(), now(), now())
		c.exec("INSERT INTO entitlements(user_id,translation_id,source,created_at,updated_at) VALUES($1,$2,$3,$4,$5)", c.uid, id, op.String(), now(), now())
		result["state"] = "completed"
		result["balance"] = balance - price
	})
	return result
}

func (c *call) groupPublisher(id int64) bool {
	return c.uid != 0 && c.user["email_verified_at"] != nil && (c.user["role"] == "admin" ||
		c.find("SELECT user_id FROM group_user WHERE group_id=$1 AND user_id=$2 AND role='owner'", id, c.uid) != nil)
}

func groupPosts(c *call) any {
	id := c.id()
	g := c.one("SELECT id,name,slug FROM translation_groups WHERE id=$1", id)
	if c.r.Method == "GET" {
		query, args := "SELECT id,title,body,created_at FROM group_posts WHERE group_id=$1", []any{id}
		if c.r.URL.Query().Has("post") {
			query += " AND id=$2"
			args = append(args, integer(c.r.URL.Query().Get("post"), "post", 1, 1<<60))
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
		if existing := c.find("SELECT id,title,body,group_id FROM group_posts WHERE author_id=$1 AND operation=$2", c.uid, op.String()); existing != nil {
			require(num(existing["group_id"]) == id && existing["title"] == title && existing["body"] == body, 409, "operation")
			post = existing["id"]
			return
		}
		post = c.insert("INSERT INTO group_posts(group_id,author_id,operation,title,body,created_at) VALUES($1,$2,$3,$4,$5,$6)", id, c.uid, op.String(), title, body, now())
		audit(c.queries, c.uid, "group.post", post, Row{"group_id": id})
		enqueue(c.queries, "group_post", nil, id, nil, "group:post:"+str(post), Row{"kind": "group_post", "group_id": id, "post_id": post, "title": str(g["name"]) + " · " + title, "url": "/translators/" + str(g["slug"]) + "/posts#post-" + str(post)})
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
		c.one("SELECT id FROM published_novels WHERE id=$1 FOR UPDATE", id)
		n := c.one("SELECT id,title,slug,status,published_at FROM novels WHERE id=$1", id)
		if n["status"] == state {
			return
		}
		c.exec("UPDATE novels SET status=$1,updated_at=$2 WHERE id=$3", state, now(), id)
		audit(c.queries, c.uid, "novel.status", id, Row{"status": state})
		if c.find("SELECT id FROM published_novels WHERE id=$1", id) == nil {
			return
		}
		event := "novel:status:" + uuid.NewString()
		enqueue(c.queries, "status", id, nil, nil, event, Row{"kind": "status", "novel_id": id, "url": novelURL(n), "title": fmt.Sprintf("%v · %s", n["title"], statuses[state])})
	})
	return redirect("/admin")
}
