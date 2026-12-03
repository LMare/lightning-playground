CREATE TABLE accounts (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    username TEXT NOT NULL CONSTRAINT accounts_username_key UNIQUE,
    role TEXT NOT NULL CHECK (role IN ('admin', 'user')),
    node_id TEXT NULL,
    password_hash BYTEA NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- one account per node at most, any number of accounts without a node
CREATE UNIQUE INDEX accounts_node_id_key ON accounts (node_id) WHERE node_id IS NOT NULL;
