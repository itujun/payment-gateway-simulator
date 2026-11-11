ALTER TABLE merchants ALTER COLUMN callback_url DROP NOT NULL;
UPDATE merchants SET callback_url = NULL WHERE callback_url = '';
ALTER TABLE merchants ADD CONSTRAINT chk_merchants_callback_url_not_empty CHECK (callback_url <> '');
