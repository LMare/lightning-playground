package domain

import "context"

// Actor is on whose behalf the nodes are driven: it decides with which rights they are. Its zero
// value has access to no node.
type Actor struct {
	admin   bool
	ownerID string
	node    NodeID
}

// AdminActor drives every node with every right.
func AdminActor() Actor { return Actor{admin: true} }

// UserActor drives the node of its owner, with the rights of a user. A zero node means the owner
// has none.
func UserActor(ownerID string, node NodeID) Actor { return Actor{ownerID: ownerID, node: node} }

// IsAdmin tells whether the actor has every right.
func (a Actor) IsAdmin() bool { return a.admin }

// OwnerID identifies the user acting, "" for the admin.
func (a Actor) OwnerID() string { return a.ownerID }

// CanAccess tells whether the actor may drive the node.
func (a Actor) CanAccess(id NodeID) bool {
	return a.admin || (a.ownerID != "" && a.node != "" && a.node == id)
}

type actorKey struct{}

// WithActor returns a context whose work is done on behalf of the actor. A context detached from it
// (context.WithoutCancel) keeps the actor.
func WithActor(ctx context.Context, actor Actor) context.Context {
	return context.WithValue(ctx, actorKey{}, actor)
}

// ActorFrom returns the actor of the context. Without one, the work is done by the application
// itself.
func ActorFrom(ctx context.Context) (Actor, bool) {
	actor, ok := ctx.Value(actorKey{}).(Actor)
	return actor, ok
}
