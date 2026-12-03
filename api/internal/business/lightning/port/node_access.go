package port

import "context"

// NodeAccessRevoker is the outbound port to withdraw the access a user was given to a node.
type NodeAccessRevoker interface {
	// RevokeAccess forgets the credential of the owner and revokes it on its node. Without one, it
	// does nothing. A node that cannot revoke it is not an error, a credential that cannot be
	// forgotten is.
	RevokeAccess(ctx context.Context, ownerID string) error
}
