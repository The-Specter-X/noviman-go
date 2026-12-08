CREATE TABLE IF NOT EXISTS go_group_preferences (
 user_id @FK NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 group_id @FK NOT NULL REFERENCES `groups`(id) ON DELETE CASCADE,
 position INTEGER NOT NULL,
 PRIMARY KEY(user_id,group_id),
 UNIQUE(user_id,position)
);
CREATE INDEX IF NOT EXISTS go_followers_by_group ON follows(group_id,user_id);
CREATE TABLE IF NOT EXISTS go_admin_credits (
 operation VARCHAR(36) PRIMARY KEY,
 admin_id @FK NOT NULL REFERENCES users(id),
 user_id @FK NOT NULL REFERENCES users(id),
 entry_id @FK NOT NULL UNIQUE REFERENCES wallet_entries(id)
);
CREATE TABLE IF NOT EXISTS go_login_history (
 id @PK, user_id @FK NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 channel VARCHAR(12) NOT NULL, success INTEGER NOT NULL, created_at DATETIME NOT NULL
);
CREATE INDEX IF NOT EXISTS go_login_history_user ON go_login_history(user_id,id);
CREATE TABLE IF NOT EXISTS go_read_visits (
 id @PK, user_id @FK NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 translation_id @FK NOT NULL REFERENCES translations(id) ON DELETE CASCADE, created_at DATETIME NOT NULL
);
CREATE INDEX IF NOT EXISTS go_read_visits_user ON go_read_visits(user_id,id);
CREATE TABLE IF NOT EXISTS go_comic_series (
 novel_id @FK PRIMARY KEY REFERENCES novels(id) ON DELETE CASCADE
);
CREATE TABLE IF NOT EXISTS go_chapter_rates (
 kind VARCHAR(8) PRIMARY KEY, coins INTEGER NOT NULL
);
