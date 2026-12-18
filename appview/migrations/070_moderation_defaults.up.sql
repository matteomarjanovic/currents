ALTER TABLE moderation_pref
    ALTER COLUMN porn SET DEFAULT 'hide',
    ALTER COLUMN sexual SET DEFAULT 'hide',
    ALTER COLUMN nudity SET DEFAULT 'hide',
    ALTER COLUMN graphic_media SET DEFAULT 'hide';
