package lnd

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"time"

	lnrpc "github.com/Lmare/lightning-playground/api/gRPC/github.com/lightningnetwork/lnd/lnrpc"
	"github.com/Lmare/lightning-playground/api/internal/business/lightning/domain"
	"github.com/Lmare/lightning-playground/api/internal/business/lightning/port"
	exception "github.com/Lmare/lightning-playground/api/internal/shared/exception"
)

// userPermissions is everything the macaroon baked for a user allows: the only list to review. It
// holds no macaroon, signer or uri permission, so a user cannot bake or revoke macaroons, nor sign
// with the keys of the node.
var userPermissions = []*lnrpc.MacaroonPermission{
	{Entity: "info", Action: "read"},
	{Entity: "onchain", Action: "read"},
	{Entity: "onchain", Action: "write"},
	{Entity: "offchain", Action: "read"},
	{Entity: "offchain", Action: "write"},
	{Entity: "invoices", Action: "read"},
	{Entity: "invoices", Action: "write"},
	{Entity: "peers", Action: "read"},
	{Entity: "peers", Action: "write"},
	{Entity: "address", Action: "read"},
	{Entity: "address", Action: "write"},
}

// revocationTimeout bounds a revocation, which goes on even when its request is cancelled.
const revocationTimeout = 10 * time.Second

// NodeCredential is the macaroon of a user on their node.
type NodeCredential struct {
	NodeID domain.NodeID
	// RootKeyID is the LND root key the macaroon is baked under; deleting it revokes the macaroon.
	RootKeyID uint64
	Macaroon  []byte // empty until baked
}

// MacaroonStore keeps one credential per user, shared by the api instances.
type MacaroonStore interface {
	// Reserve returns the credential of the owner; without one, it creates it for node with a root
	// key id never used before. An existing one is returned as is, even for another node. A store
	// knowing who owns which node creates none for a node the owner does not own
	// (domain.ErrNodeForbidden).
	Reserve(ctx context.Context, ownerID string, node domain.NodeID) (NodeCredential, error)
	// Save stores the macaroon only if the credential of the owner still has rootKeyID.
	Save(ctx context.Context, ownerID string, rootKeyID uint64, macaroon []byte) error
	// Delete removes and returns the credential of the owner; false when there was none.
	Delete(ctx context.Context, ownerID string) (NodeCredential, bool, error)
}

// OwnershipMacaroonStore is a MacaroonStore knowing who owns which node, so that a request made on
// behalf of a former owner of a node cannot replace the credential of the current one.
type OwnershipMacaroonStore interface {
	MacaroonStore
	// DeleteStale removes and returns the credential of the owner when it is for another node than
	// node, and only while the owner owns node; false when nothing was removed.
	DeleteStale(ctx context.Context, ownerID string, node domain.NodeID) (NodeCredential, bool, error)
}

// WithMacaroonStore lets the gateway bake and keep the macaroons of the users. Without it, they are
// refused.
func WithMacaroonStore(store MacaroonStore) GatewayOption {
	return func(g *Gateway) { g.macaroons = store }
}

var _ port.NodeAccessRevoker = (*Gateway)(nil)

// RevokeAccess forgets the credential of the owner, then deletes its root key on its node. A node
// that cannot do it is only logged: the macaroon never left the application, which forgot it.
func (g *Gateway) RevokeAccess(ctx context.Context, ownerID string) error {
	if g.macaroons == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), revocationTimeout)
	defer cancel()

	credential, found, err := g.macaroons.Delete(ctx, ownerID)
	if err != nil {
		return exception.NewError(fmt.Sprintf("Unable to forget the macaroon of account %q", ownerID), err)
	}
	if found {
		g.deleteRootKey(ctx, credential)
	}
	return nil
}

// userMacaroon returns the macaroon of the user acting on the node, baking it first when there is
// none. It never gives the admin one instead.
func (g *Gateway) userMacaroon(ctx context.Context, actor domain.Actor, id domain.NodeID) ([]byte, error) {
	if !actor.CanAccess(id) {
		return nil, exception.NewError(fmt.Sprintf("Node[%s] is not the node of the user", id), domain.ErrNodeForbidden)
	}
	if g.macaroons == nil {
		return nil, exception.NewError(fmt.Sprintf("No macaroon store to open Node[%s] for a user", id), nil)
	}
	credential, err := g.reserveCredential(ctx, actor.OwnerID(), id)
	if err != nil {
		return nil, exception.NewError(fmt.Sprintf("Unable to get the macaroon of the user of Node[%s]", id), err)
	}
	if len(credential.Macaroon) > 0 {
		return credential.Macaroon, nil
	}
	return g.bakeMacaroon(ctx, actor.OwnerID(), credential)
}

// reserveCredential returns the credential of the owner for the node. One left for another node is
// stale: it is revoked there before a new one is reserved.
func (g *Gateway) reserveCredential(ctx context.Context, ownerID string, id domain.NodeID) (NodeCredential, error) {
	credential, err := g.macaroons.Reserve(ctx, ownerID, id)
	if err != nil || credential.NodeID == id {
		return credential, err
	}

	deleteStale := func() (NodeCredential, bool, error) { return g.macaroons.Delete(ctx, ownerID) }
	if store, ok := g.macaroons.(OwnershipMacaroonStore); ok {
		deleteStale = func() (NodeCredential, bool, error) { return store.DeleteStale(ctx, ownerID, id) }
	}
	stale, found, err := deleteStale()
	if err != nil {
		return NodeCredential{}, err
	}
	if found {
		g.deleteRootKey(ctx, stale)
	}

	credential, err = g.macaroons.Reserve(ctx, ownerID, id)
	if err != nil {
		return NodeCredential{}, err
	}
	// still the other node: the one asked for is not the node of the owner any more
	if credential.NodeID != id {
		return NodeCredential{}, domain.ErrNodeForbidden
	}
	return credential, nil
}

// bakeMacaroon bakes the macaroon of a reserved credential and saves it. A node that cannot bake is
// not ready (domain.ErrWalletNotReady).
func (g *Gateway) bakeMacaroon(ctx context.Context, ownerID string, credential NodeCredential) ([]byte, error) {
	id := credential.NodeID
	macaroon, err := g.askMacaroon(ctx, credential)
	if err != nil {
		return nil, exception.NewError(fmt.Sprintf("Unable to bake a macaroon on Node[%s]", id),
			fmt.Errorf("%w: %w", domain.ErrWalletNotReady, err))
	}
	if err := g.macaroons.Save(ctx, ownerID, credential.RootKeyID, macaroon); err != nil {
		return nil, exception.NewError(fmt.Sprintf("Unable to save the macaroon of Node[%s]", id), err)
	}

	// The access may have been revoked during the bake, and LND then creates the deleted root key
	// again: it is deleted once more.
	current, err := g.macaroons.Reserve(ctx, ownerID, id)
	if errors.Is(err, domain.ErrNodeForbidden) || (err == nil && current.RootKeyID != credential.RootKeyID) {
		g.deleteRootKey(ctx, credential)
		return nil, exception.NewError(fmt.Sprintf("Access to Node[%s] revoked while baking", id), domain.ErrNodeForbidden)
	}
	if err != nil {
		return nil, exception.NewError(fmt.Sprintf("Unable to check the macaroon of Node[%s]", id), err)
	}
	return macaroon, nil
}

// askMacaroon has the node of the credential bake it, with the admin macaroon. The macaroon never
// goes into an error or a log.
func (g *Gateway) askMacaroon(ctx context.Context, credential NodeCredential) ([]byte, error) {
	client, err := g.dial(credential.NodeID, g.resolver.Resolve(credential.NodeID))
	if err != nil {
		return nil, err
	}
	defer client.Close()

	resp, err := client.GetLightningClient().BakeMacaroon(ctx, &lnrpc.BakeMacaroonRequest{
		Permissions: userPermissions,
		RootKeyId:   credential.RootKeyID,
	})
	if err != nil {
		return nil, err
	}
	macaroon, err := hex.DecodeString(resp.GetMacaroon())
	if err != nil || len(macaroon) == 0 {
		return nil, errors.New("LND answered no usable macaroon")
	}
	return macaroon, nil
}

// deleteRootKey revokes on its node every macaroon of the credential, with the admin macaroon. A
// failure is only logged.
func (g *Gateway) deleteRootKey(ctx context.Context, credential NodeCredential) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), revocationTimeout)
	defer cancel()

	err := func() error {
		client, err := g.dial(credential.NodeID, g.resolver.Resolve(credential.NodeID))
		if err != nil {
			return err
		}
		defer client.Close()
		_, err = client.GetLightningClient().DeleteMacaroonID(ctx, &lnrpc.DeleteMacaroonIDRequest{RootKeyId: credential.RootKeyID})
		return err
	}()
	if err != nil {
		log.Printf("[WARN] root key %d not deleted on node %q, its macaroon is forgotten: %v", credential.RootKeyID, credential.NodeID, err)
	}
}
