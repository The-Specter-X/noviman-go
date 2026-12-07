CREATE TABLE IF NOT EXISTS go_reader_settings (
 user_id @FK PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
 auto_unlock INTEGER NOT NULL DEFAULT 0,
 chapter_alerts INTEGER NOT NULL DEFAULT 1,
 status_alerts INTEGER NOT NULL DEFAULT 1,
 group_alerts INTEGER NOT NULL DEFAULT 1,
 site_alerts INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS go_group_posts (
 id @PK,
 group_id @FK NOT NULL REFERENCES `groups`(id),
 author_id @FK NOT NULL REFERENCES users(id),
 operation VARCHAR(36) NOT NULL,
 title VARCHAR(150) NOT NULL,
 body TEXT NOT NULL,
 created_at DATETIME NOT NULL,
 UNIQUE(author_id,operation)
);
CREATE INDEX IF NOT EXISTS go_group_posts_group ON go_group_posts(group_id,id);
