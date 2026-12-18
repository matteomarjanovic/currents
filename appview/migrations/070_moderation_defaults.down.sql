ALTER TABLE moderation_pref
    ALTER COLUMN porn SET DEFAULT 'blur',
    ALTER COLUMN sexual SET DEFAULT 'blur',
    ALTER COLUMN nudity SET DEFAULT 'blur',
    ALTER COLUMN graphic_media SET DEFAULT 'blur';
