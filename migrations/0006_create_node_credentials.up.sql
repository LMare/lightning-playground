-- LND root key ids of the macaroons baked for the users, never used twice. 0 is the default root
-- key of a node, which cannot be deleted.
CREATE SEQUENCE macaroon_root_key_id AS BIGINT MINVALUE 1000 START WITH 1000;

-- one credential per user, for one node; macaroon stays NULL until it is baked
CREATE TABLE node_credentials (
    owner_id UUID PRIMARY KEY REFERENCES accounts (id) ON DELETE CASCADE,
    node_id TEXT NOT NULL,
    root_key_id BIGINT NOT NULL CONSTRAINT node_credentials_root_key_id_key UNIQUE DEFAULT nextval('macaroon_root_key_id'),
    macaroon BYTEA NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
