CREATE TABLE staff_roles (
 user_id bigint NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 role text NOT NULL CHECK (role IN ('comments','series','tickets')),
 PRIMARY KEY(user_id,role)
);
CREATE TABLE staff_mfa (
 user_id bigint PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
 secret text NOT NULL,
 last_step bigint NOT NULL DEFAULT -1
);
ALTER TABLE sessions ADD COLUMN mfa_verified boolean NOT NULL DEFAULT false;
ALTER TABLE sessions ADD COLUMN enrollment text;
ALTER TABLE sessions ADD COLUMN enrollment_until timestamptz;

ALTER TABLE reports ALTER COLUMN comment_id DROP NOT NULL;
ALTER TABLE reports ADD COLUMN novel_id bigint REFERENCES novels(id);
ALTER TABLE reports ADD CONSTRAINT report_target CHECK (num_nonnulls(comment_id, novel_id)=1);
ALTER TABLE reports ADD UNIQUE(user_id,novel_id);
CREATE INDEX unresolved_reports ON reports(id) WHERE resolved_at IS NULL;
CREATE INDEX reports_by_series ON reports(novel_id,id) WHERE resolved_at IS NULL AND novel_id IS NOT NULL;
CREATE INDEX reports_by_comment ON reports(comment_id,id) WHERE resolved_at IS NULL AND comment_id IS NOT NULL;
CREATE INDEX hidden_comments ON comments(hidden_at DESC,id) WHERE hidden_at IS NOT NULL;
CREATE INDEX moderation_series ON novels(visibility,id DESC);
CREATE TABLE notification_jobs (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 kind text NOT NULL CHECK (kind IN ('chapter','project','status','group_post')),
 novel_id bigint REFERENCES novels(id),
 group_id bigint REFERENCES translation_groups(id),
 chapter_id bigint REFERENCES chapters(id),
 event_key text NOT NULL UNIQUE,
 payload jsonb NOT NULL,
 last_user_id bigint NOT NULL DEFAULT 0,
 created_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE import_receipt (
 singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
 imported_at timestamptz NOT NULL DEFAULT now(),
 counts jsonb NOT NULL
);
