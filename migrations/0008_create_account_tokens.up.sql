ALTER TABLE accounts ADD COLUMN email TEXT;

-- Emails are stored in lower case; a plain unique index allows several NULLs.
CREATE UNIQUE INDEX accounts_email_key ON accounts (email);

CREATE TABLE account_tokens (
    token_hash BYTEA PRIMARY KEY,
    account_id UUID NOT NULL REFERENCES accounts (id) ON DELETE CASCADE,
    purpose TEXT NOT NULL CHECK (purpose IN ('invite', 'reset')),
    expires_at TIMESTAMPTZ NOT NULL,
    used_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX account_tokens_account_idx ON account_tokens (account_id, purpose);
