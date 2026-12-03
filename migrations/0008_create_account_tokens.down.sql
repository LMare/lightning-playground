DROP INDEX IF EXISTS account_tokens_account_idx;
DROP TABLE IF EXISTS account_tokens;
DROP INDEX IF EXISTS accounts_email_key;
ALTER TABLE accounts DROP COLUMN IF EXISTS email;
