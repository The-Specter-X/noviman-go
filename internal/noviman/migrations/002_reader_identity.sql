-- Stable per-account storage namespace. A fresh database that reuses a
-- numeric id still generates a different key. Restores keep the original.
ALTER TABLE users ADD COLUMN account_key uuid NOT NULL DEFAULT gen_random_uuid();
ALTER TABLE users ADD CONSTRAINT users_account_key_unique UNIQUE(account_key);

-- Common read path for visible chapters, including scheduled release checks.
CREATE INDEX published_chapters ON translations(chapter_id, published_at DESC)
    INCLUDE (id,group_id) WHERE state='published';
CREATE INDEX chapter_numbers ON chapters(novel_id, number) INCLUDE (id);
