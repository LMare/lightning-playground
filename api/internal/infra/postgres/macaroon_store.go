package postgres

import (
	"context"
	"database/sql"
	"errors"

	lightning "github.com/Lmare/lightning-playground/api/internal/business/lightning/domain"
	lnd "github.com/Lmare/lightning-playground/api/internal/infra/grpc/lnd"
	exception "github.com/Lmare/lightning-playground/api/internal/shared/exception"
)

const credentialColumns = "node_id, root_key_id, macaroon"

// ownedNode selects the account only while it owns the node, and locks it until the end of the
// statement: a change of its node waits, so what the statement writes is there to be revoked after
// that change; a change already running is waited for, and then nothing is selected.
const ownedNode = "SELECT id FROM accounts WHERE id = $1 AND node_id = $2 FOR SHARE"

// PostgresMacaroonStore stores the macaroons of the users in the node_credentials table.
type PostgresMacaroonStore struct {
	db *sql.DB
}

var _ lnd.OwnershipMacaroonStore = (*PostgresMacaroonStore)(nil)

// NewPostgresMacaroonStore builds the macaroon store.
func NewPostgresMacaroonStore(db *sql.DB) *PostgresMacaroonStore {
	return &PostgresMacaroonStore{db: db}
}

// scanCredential reads one credential; false when the query found none.
func scanCredential(r row) (lnd.NodeCredential, bool, error) {
	var credential lnd.NodeCredential
	var nodeID string
	var rootKeyID int64
	err := r.Scan(&nodeID, &rootKeyID, &credential.Macaroon)
	if errors.Is(err, sql.ErrNoRows) {
		return lnd.NodeCredential{}, false, nil
	}
	if err != nil {
		return lnd.NodeCredential{}, false, exception.NewError("Query on the node credentials failed", err)
	}
	credential.NodeID = lightning.NodeID(nodeID)
	credential.RootKeyID = uint64(rootKeyID)
	return credential, true, nil
}

func (s *PostgresMacaroonStore) find(ctx context.Context, ownerID string) (lnd.NodeCredential, bool, error) {
	return scanCredential(s.db.QueryRowContext(ctx,
		"SELECT "+credentialColumns+" FROM node_credentials WHERE owner_id = $1", ownerID))
}

// Reserve returns the credential of the owner; without one, it creates it for node with the next
// root key id, only while the account owns the node (lightning.ErrNodeForbidden otherwise). Calls
// made at the same time, by any api instance, get the same credential.
func (s *PostgresMacaroonStore) Reserve(ctx context.Context, ownerID string, node lightning.NodeID) (lnd.NodeCredential, error) {
	// read first: every request of a user comes here, and an insert would use up a root key id
	credential, found, err := s.find(ctx, ownerID)
	if err != nil || found {
		return credential, err
	}
	_, err = s.db.ExecContext(ctx,
		`WITH owner AS (`+ownedNode+`)
		INSERT INTO node_credentials (owner_id, node_id) SELECT id, $2 FROM owner
		ON CONFLICT (owner_id) DO NOTHING`, ownerID, string(node))
	if err != nil {
		return lnd.NodeCredential{}, exception.NewError("Cannot create a node credential", err)
	}
	credential, found, err = s.find(ctx, ownerID)
	if err != nil {
		return lnd.NodeCredential{}, err
	}
	if !found {
		return lnd.NodeCredential{}, lightning.ErrNodeForbidden
	}
	return credential, nil
}

// Save stores the macaroon only if the credential of the owner still has rootKeyID.
func (s *PostgresMacaroonStore) Save(ctx context.Context, ownerID string, rootKeyID uint64, macaroon []byte) error {
	_, err := s.db.ExecContext(ctx,
		"UPDATE node_credentials SET macaroon = $3 WHERE owner_id = $1 AND root_key_id = $2",
		ownerID, int64(rootKeyID), macaroon)
	if err != nil {
		return exception.NewError("Cannot save a node credential", err)
	}
	return nil
}

// Delete removes and returns the credential of the owner; false when there was none.
func (s *PostgresMacaroonStore) Delete(ctx context.Context, ownerID string) (lnd.NodeCredential, bool, error) {
	return scanCredential(s.db.QueryRowContext(ctx,
		"DELETE FROM node_credentials WHERE owner_id = $1 RETURNING "+credentialColumns, ownerID))
}

// DeleteStale removes and returns the credential of the owner when it is for another node than
// node, and only while the account owns node; false when nothing was removed.
func (s *PostgresMacaroonStore) DeleteStale(ctx context.Context, ownerID string, node lightning.NodeID) (lnd.NodeCredential, bool, error) {
	return scanCredential(s.db.QueryRowContext(ctx,
		`WITH owner AS (`+ownedNode+`)
		DELETE FROM node_credentials USING owner
		WHERE node_credentials.owner_id = owner.id AND node_credentials.node_id <> $2
		RETURNING `+credentialColumns, ownerID, string(node)))
}
