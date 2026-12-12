package noviman

import (
	"math"
	"strings"

	"github.com/google/uuid"
)

func adminUsers(c *call) any {
	c.w.Header().Set("Referrer-Policy", "no-referrer")
	query := strings.TrimSpace(c.r.URL.Query().Get("q"))
	require(len([]rune(query)) <= 254, 422, "q")
	sql := "SELECT id,name,username,email,phone FROM users"
	args := []any{}
	if query != "" {
		word := searchPattern(strings.ToLower(query))
		sql += " WHERE LOWER(username) LIKE $1 ESCAPE '!' OR LOWER(name) LIKE $2 ESCAPE '!' OR LOWER(email) LIKE $3 ESCAPE '!' OR phone LIKE $4 ESCAPE '!' OR id=$5"
		args = []any{word, word, word, searchPattern(normalize(query)), num(normalize(query))}
	}
	p := c.page(sql+" ORDER BY username,id", args, 30)
	p["search"] = query
	return p
}

const readJoins = " JOIN translations t ON t.id=r.translation_id JOIN chapters ch ON ch.id=t.chapter_id JOIN novels n ON n.id=ch.novel_id JOIN translation_groups g ON g.id=t.group_id"
const chapterLabels = "n.id AS novel_id,n.title AS novel,ch.number,g.name AS team,t.title"

func adminUser(c *call) any {
	id := c.id()
	user := c.one("SELECT id,name,username,email,phone,created_at,role,email_verified_at FROM users WHERE id=$1", id)
	section := c.r.URL.Query().Get("section")
	args := []any{id}
	var sql string
	switch section {
	case "", "purchases":
		section = "purchases"
		sql = "SELECT r.id," + chapterLabels + ",r.created_at,o.coins,r.source FROM entitlements r" + readJoins + " LEFT JOIN orders o ON o.id::text=r.source AND o.user_id=r.user_id AND o.kind='unlock' WHERE r.user_id=$1 ORDER BY r.created_at DESC,r.id DESC"
	case "orders", "topups":
		sql = "SELECT o.id,o.kind,o.state,o.coins,o.rials,o.reference,o.created_at,p.name AS package,t.title AS translation FROM orders o LEFT JOIN coin_packages p ON o.kind='topup' AND p.id=o.item LEFT JOIN translations t ON o.kind='unlock' AND t.id=o.item WHERE o.user_id=$1"
		if section == "topups" {
			sql += " AND o.kind='topup'"
		}
		sql += " ORDER BY o.created_at DESC,o.id DESC"
	case "wallet":
		sql = "SELECT w.id,w.coins,w.description,w.created_at,u.username AS operator FROM wallet_entries w LEFT JOIN admin_credits a ON a.entry_id=w.id LEFT JOIN users u ON u.id=a.admin_id WHERE w.user_id=$1 ORDER BY w.id DESC"
	case "series":
		sql = "SELECT n.id AS novel_id,n.title AS novel,COUNT(DISTINCT ch.id) AS chapters,MAX(COALESCE(r.opened_at,r.updated_at)) AS last_opened FROM reading_progress r" + readJoins + " WHERE r.user_id=$1 GROUP BY n.id,n.title ORDER BY last_opened DESC,n.id"
	case "reading", "visits":
		if section == "reading" {
			sql = "SELECT r.id," + chapterLabels + ",r.percent,r.completed_at,COALESCE(r.opened_at,r.updated_at) AS stamp FROM reading_progress r" + readJoins
		} else {
			sql = "SELECT r.id," + chapterLabels + ",r.created_at AS stamp FROM read_visits r" + readJoins
		}
		sql += " WHERE r.user_id=$1"
		if series := c.r.URL.Query().Get("series"); series != "" {
			sql += " AND n.id=$2"
			args = append(args, integer(series, "series", 1, 1<<60))
		}
		sql += " ORDER BY stamp DESC,r.id DESC"
	case "logins":
		sql = "SELECT id,created_at,channel,success FROM login_history WHERE user_id=$1 ORDER BY id DESC"
	default:
		panic(failure{404, "بخش پیدا نشد"})
	}
	p := c.page(sql, args, 30)
	if section == "orders" || section == "topups" {
		labels := map[string]string{"completed": "انجام‌شده", "created": "ثبت‌شده", "pending": "در انتظار پرداخت", "failed": "ناموفق", "cancelled": "لغوشده", "insufficient": "موجودی ناکافی", "owned": "خریداری‌شده"}
		for _, item := range p["data"].([]Row) {
			label := labels[str(item["state"])]
			if label == "" {
				label = str(item["state"])
			}
			item["state_label"] = label
		}
	}
	p["member"], p["section"], p["operation"] = user, section, uuid.NewString()
	p["mfaReady"] = c.find("SELECT 1 FROM staff_mfa WHERE user_id=$1", id) != nil
	for _, r := range c.rows("SELECT role FROM staff_roles WHERE user_id=$1", id) {
		user[str(r["role"])] = true
	}
	p["balance"] = c.one("SELECT COALESCE(SUM(coins),0) AS balance FROM wallet_entries WHERE user_id=$1", id)["balance"]
	return p
}

func adminCredit(c *call) any {
	id := c.id()
	amount := c.int("coins", 1, math.MaxInt32)
	reason := c.text("reason", 200, true)
	op, err := uuid.Parse(c.text("operation", 36, true))
	require(err == nil, 422, "operation")
	c.atomic(func() {
		c.lockUser(id)
		c.one("SELECT id FROM users WHERE id=$1", id)
		if old := c.find("SELECT a.user_id,a.admin_id,w.coins,w.description FROM admin_credits a JOIN wallet_entries w ON w.id=a.entry_id WHERE a.operation=$1", op.String()); old != nil {
			require(num(old["user_id"]) == id && num(old["admin_id"]) == c.uid && num(old["coins"]) == amount && old["description"] == reason, 409, "این درخواست قبلاً با جزئیات دیگری ثبت شده است")
			return
		}
		entry := c.insert("INSERT INTO wallet_entries(user_id,coins,description,source,created_at,updated_at) VALUES($1,$2,$3,$4,$5,$6)", id, amount, reason, "admin:"+op.String(), now(), now())
		c.exec("INSERT INTO admin_credits(operation,admin_id,user_id,entry_id) VALUES($1,$2,$3,$4)", op.String(), c.uid, id, entry)
		audit(c.queries, c.uid, "wallet.credit", id, Row{"entry": entry, "coins": amount, "reason": reason})
	})
	return redirect("/admin/users/" + str(id) + "?section=wallet")
}
