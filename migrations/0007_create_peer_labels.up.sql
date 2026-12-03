-- names given by the admin to the peers of the nodes; VARCHAR(64) counts characters, not bytes
CREATE TABLE peer_labels (
    pubkey TEXT PRIMARY KEY CHECK (pubkey ~ '^[0-9a-f]{66}$'),
    label VARCHAR(64) NOT NULL CHECK (label <> ''),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
