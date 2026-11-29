-- a single row, once the first-run setup is completed
CREATE TABLE setup_state (
    singleton BOOLEAN PRIMARY KEY DEFAULT TRUE CHECK (singleton),
    completed_at TIMESTAMPTZ NOT NULL
);

CREATE TABLE setup_codes (
    code_hash BYTEA PRIMARY KEY,
    expires_at TIMESTAMPTZ NOT NULL
);
