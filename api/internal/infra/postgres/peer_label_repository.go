package postgres

import (
	"context"
	"database/sql"

	"github.com/Lmare/lightning-playground/api/internal/business/lightning/domain"
	"github.com/Lmare/lightning-playground/api/internal/business/lightning/port"
	exception "github.com/Lmare/lightning-playground/api/internal/shared/exception"
)

// PostgresPeerLabelRepository stores the peer labels in the peer_labels table.
type PostgresPeerLabelRepository struct {
	db *sql.DB
}

var _ port.PeerLabelRepository = (*PostgresPeerLabelRepository)(nil)

// NewPostgresPeerLabelRepository builds the peer label repository.
func NewPostgresPeerLabelRepository(db *sql.DB) *PostgresPeerLabelRepository {
	return &PostgresPeerLabelRepository{db: db}
}

func (r *PostgresPeerLabelRepository) FindAll(ctx context.Context) ([]domain.PeerLabel, error) {
	rows, err := r.db.QueryContext(ctx, "SELECT pubkey, label FROM peer_labels ORDER BY label, pubkey")
	if err != nil {
		return nil, exception.NewError("Query on the peer labels failed", err)
	}
	defer rows.Close()
	labels := []domain.PeerLabel{}
	for rows.Next() {
		var pubKey, label string
		if err := rows.Scan(&pubKey, &label); err != nil {
			return nil, exception.NewError("Reading a peer label failed", err)
		}
		labels = append(labels, domain.PeerLabel{PubKey: domain.PeerPubKey(pubKey), Label: label})
	}
	if err := rows.Err(); err != nil {
		return nil, exception.NewError("Reading the peer labels failed", err)
	}
	return labels, nil
}

func (r *PostgresPeerLabelRepository) Save(ctx context.Context, label domain.PeerLabel) error {
	_, err := r.db.ExecContext(ctx,
		`INSERT INTO peer_labels (pubkey, label) VALUES ($1, $2)
		 ON CONFLICT (pubkey) DO UPDATE SET label = EXCLUDED.label, updated_at = now()`,
		string(label.PubKey), label.Label)
	if err != nil {
		return exception.NewError("Saving a peer label failed", err)
	}
	return nil
}

func (r *PostgresPeerLabelRepository) Delete(ctx context.Context, pubKey domain.PeerPubKey) error {
	if _, err := r.db.ExecContext(ctx, "DELETE FROM peer_labels WHERE pubkey = $1", string(pubKey)); err != nil {
		return exception.NewError("Deleting a peer label failed", err)
	}
	return nil
}
