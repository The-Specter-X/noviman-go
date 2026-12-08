package noviman

import (
	"slices"
	"strings"
)

// Keep chapter rows, the series picker, and the account directory in the same tie order.
const followers = "(SELECT COUNT(*) FROM follows f WHERE f.group_id=g.id)"
const preferenceOrder = "CASE WHEN gp.position IS NULL THEN 1 ELSE 0 END,gp.position,"
const groupOrder = followers + " DESC,g.name,g.id"

func searchPattern(s string) string {
	return "%" + strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(s) + "%"
}

func groupDirectory(c *call) any {
	sql := "SELECT g.id,g.slug,g.name,g.bio," + followers + " AS follows_count FROM `groups` g"
	args := []any{}
	order := groupOrder
	series := c.r.PathValue("id") != ""
	if series {
		id := c.id()
		c.one("SELECT id FROM novels WHERE id=? AND published_at<=CURRENT_TIMESTAMP", id)
		sql += " LEFT JOIN go_group_preferences gp ON gp.group_id=g.id AND gp.user_id=? WHERE EXISTS(SELECT 1 FROM translations t JOIN chapters ch ON t.chapter_id=ch.id WHERE t.group_id=g.id AND ch.novel_id=? AND " + published + ")"
		args = append(args, c.uid, id)
		order = preferenceOrder + groupOrder
	} else {
		sql += " WHERE 1=1"
	}
	word := strings.TrimSpace(c.r.URL.Query().Get("q"))
	require(len([]rune(word)) <= 120, 422, "q")
	for _, part := range strings.Fields(normalize(word)) {
		sql += " AND LOWER(REPLACE(REPLACE(REPLACE(g.name,'ي','ی'),'ك','ک'),'‌',' ')) LIKE ? ESCAPE '!'"
		args = append(args, searchPattern(part))
	}
	return c.page(sql+" ORDER BY "+order, args, 24)
}

func (c *call) rankedGroups() []Row {
	return c.rows("SELECT g.id,g.name FROM go_group_preferences p JOIN `groups` g ON g.id=p.group_id WHERE p.user_id=? ORDER BY p.position", c.uid)
}

func groupIDs(value any) []int64 {
	list, ok := value.([]any)
	require(ok, 422, "فهرست گروه‌ها نامعتبر است")
	ids := make([]int64, 0, len(list))
	seen := map[int64]bool{}
	for _, v := range list {
		id := integer(v, "group_id", 1, 1<<60)
		require(!seen[id], 422, "گروه تکراری است")
		seen[id] = true
		ids = append(ids, id)
	}
	return ids
}

func accountGroups(c *call) any {
	if c.r.Method == "GET" {
		return Row{"data": c.rankedGroups()}
	}
	ids, before := groupIDs(c.form["ids"]), groupIDs(c.form["previous"])
	var result []Row
	c.atomic(func() {
		c.lockUser(c.uid)
		result = c.rankedGroups()
		saved := make([]int64, 0, len(result))
		for _, row := range result {
			saved = append(saved, num(row["id"]))
		}
		if slices.Equal(ids, saved) {
			return
		}
		require(slices.Equal(before, saved), 409, "اولویت‌های حساب تغییر کرده است")
		c.exec("DELETE FROM go_group_preferences WHERE user_id=?", c.uid)
		for i, id := range ids {
			c.one("SELECT id FROM `groups` WHERE id=?", id)
			c.exec("INSERT INTO go_group_preferences(user_id,group_id,position) VALUES(?,?,?)", c.uid, id, i+1)
		}
		result = c.rankedGroups()
	})
	return Row{"data": result}
}
