ALTER TABLE merchants DROP CONSTRAINT chk_merchants_callback_url_not_empty;
UPDATE merchants SET callback_url = '' WHERE callback_url IS NULL;
ALTER TABLE merchants ALTER COLUMN callback_url SET NOT NULL;
