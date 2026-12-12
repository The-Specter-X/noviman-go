ALTER TABLE mail_links ADD COLUMN delivery_nonce text, ADD COLUMN next_attempt timestamptz;
CREATE INDEX mail_pending ON mail_links(next_attempt) WHERE delivery_nonce IS NOT NULL;

-- A durable identity for receipts and reading activity, independent of the
-- lifetime of publishable text, revisions, images and links.
CREATE TABLE translation_records (
 id bigint PRIMARY KEY,
 novel_id bigint, novel_title text, chapter_id bigint, number integer, team text,
 removed_at timestamptz,
 CHECK (removed_at IS NULL OR num_nonnulls(novel_id,novel_title,chapter_id,number,team)=5)
);
INSERT INTO translation_records(id) SELECT id FROM translations;
CREATE FUNCTION register_translation() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 INSERT INTO translation_records(id) VALUES (NEW.id);
 RETURN NEW;
END $$;
CREATE TRIGGER register_translation AFTER INSERT ON translations
 FOR EACH ROW EXECUTE FUNCTION register_translation();

ALTER TABLE entitlements DROP CONSTRAINT entitlements_translation_id_fkey,
 ADD FOREIGN KEY(translation_id) REFERENCES translation_records(id);
ALTER TABLE reading_progress DROP CONSTRAINT reading_progress_translation_id_fkey,
 ADD FOREIGN KEY(translation_id) REFERENCES translation_records(id);
ALTER TABLE read_visits DROP CONSTRAINT read_visits_translation_id_fkey,
 ADD FOREIGN KEY(translation_id) REFERENCES translation_records(id);
CREATE INDEX purchase_translation ON entitlements(translation_id);
CREATE INDEX progress_translation ON reading_progress(translation_id);
CREATE INDEX visit_translation ON read_visits(translation_id);
CREATE INDEX segment_filename ON comic_segments(file);
CREATE INDEX removed_records ON translation_records(id) WHERE removed_at IS NOT NULL;

CREATE VIEW translation_history AS
 SELECT t.id,t.title::text AS title,n.id AS novel_id,n.title::text AS novel,
        ch.id AS chapter_id,ch.number,g.name::text AS team
 FROM translations t JOIN chapters ch ON ch.id=t.chapter_id
 JOIN novels n ON n.id=ch.novel_id JOIN translation_groups g ON g.id=t.group_id
 UNION ALL
 SELECT id,'حذف شده',novel_id,novel_title,chapter_id,number,team
 FROM translation_records WHERE removed_at IS NOT NULL;

-- Storage cleanup is durable and cannot start until the purge commits.
CREATE TABLE media_removals (
 area text NOT NULL CHECK (area IN ('public','private')), filename text NOT NULL,
 attempts integer NOT NULL DEFAULT 0, next_attempt timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(area,filename)
);
CREATE INDEX pending_media_removals ON media_removals(next_attempt);

-- Bind the definer to this installation's owner-controlled schema. Do not
-- inherit search_path from the web role, especially its temporary schema.
SELECT set_config('search_path',format('%I, pg_temp',current_schema()),true);
CREATE FUNCTION purge_deleted_series(target bigint, actor bigint, session_hash text, expected_version bigint, expected_slug text)
 RETURNS void LANGUAGE plpgsql SECURITY DEFINER SET search_path FROM CURRENT AS $$
BEGIN
 IF NOT EXISTS (SELECT 1 FROM users u JOIN sessions s ON s.user_id=u.id
                WHERE u.id=actor AND u.role='admin' AND u.email_verified_at IS NOT NULL
                  AND s.digest=session_hash AND s.kind='web' AND s.expires>now() AND s.mfa_verified)
 THEN RAISE EXCEPTION 'verified admin session required'; END IF;
 PERFORM 1 FROM novels WHERE id=target AND moderation_version=expected_version
    AND visibility='deleted' AND slug=expected_slug FOR UPDATE;
 IF NOT FOUND THEN RAISE EXCEPTION 'deleted series did not match'; END IF;

 UPDATE translation_records r SET novel_id=n.id,novel_title=n.title,chapter_id=ch.id,
   number=ch.number,team=g.name,removed_at=now()
 FROM translations t JOIN chapters ch ON ch.id=t.chapter_id JOIN novels n ON n.id=ch.novel_id
 JOIN translation_groups g ON g.id=t.group_id
 WHERE n.id=target AND r.id=t.id AND
   (EXISTS (SELECT 1 FROM entitlements WHERE translation_id=t.id) OR
    EXISTS (SELECT 1 FROM reading_progress WHERE translation_id=t.id) OR
    EXISTS (SELECT 1 FROM read_visits WHERE translation_id=t.id));

 INSERT INTO media_removals(area,filename)
 SELECT 'private',s.file FROM comic_segments s JOIN translations t ON t.id=s.translation_id
 JOIN chapters ch ON ch.id=t.chapter_id WHERE ch.novel_id=target
 UNION SELECT 'public',image FROM comments WHERE novel_id=target AND image IS NOT NULL
 ON CONFLICT DO NOTHING;

 DELETE FROM notification_jobs WHERE novel_id=target;
 DELETE FROM notifications WHERE data->>'novel_id'=target::text OR
   (data->>'url' LIKE '/novels/%' AND split_part(split_part(data->>'url','?',1),'/',3)=expected_slug);
 UPDATE sessions SET bookmark=NULL,bookmark_until=NULL WHERE bookmark=target;
 DELETE FROM reactions WHERE (target_type='novel' AND target_id=target) OR
   (target_type='chapter' AND target_id IN (SELECT id FROM chapters WHERE novel_id=target));
 DELETE FROM reports WHERE novel_id=target;
 DELETE FROM comments WHERE novel_id=target;
 DELETE FROM translation_revisions r USING translations t,chapters ch
  WHERE r.translation_id=t.id AND t.chapter_id=ch.id AND ch.novel_id=target;
 -- Cascades remove segment manifests, comment reports/votes, genre links,
 -- bookmarks and ratings. Keep identity rows to prevent future ID reuse.
 DELETE FROM translations t USING chapters ch WHERE t.chapter_id=ch.id AND ch.novel_id=target;
 DELETE FROM chapters WHERE novel_id=target;
 DELETE FROM projects WHERE novel_id=target;
 DELETE FROM novels WHERE id=target;
END $$;
REVOKE ALL ON FUNCTION purge_deleted_series(bigint,bigint,text,bigint,text) FROM PUBLIC;
