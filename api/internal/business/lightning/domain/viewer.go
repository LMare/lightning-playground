package domain

import "errors"

// ErrNodeForbidden is returned when someone acts on a node they have no access to.
var ErrNodeForbidden = errors.New("node access forbidden")

// Viewer is who looks at the nodes. Its zero value has access to none.
type Viewer struct {
	admin bool
	node  NodeID
}

// AdminViewer has access to every node.
func AdminViewer() Viewer { return Viewer{admin: true} }

// NodeViewer has access to one node.
func NodeViewer(id NodeID) Viewer { return Viewer{node: id} }

// NoNodeViewer has access to no node.
func NoNodeViewer() Viewer { return Viewer{} }

// HasNode tells whether the viewer has access to at least one node.
func (v Viewer) HasNode() bool { return v.admin || v.node != "" }

// CanAccess tells whether the viewer may see and drive the node.
func (v Viewer) CanAccess(id NodeID) bool {
	return v.admin || (v.node != "" && v.node == id)
}
