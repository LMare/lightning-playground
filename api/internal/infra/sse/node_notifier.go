package sse

import (
	"fmt"
	"log"

	"github.com/Lmare/lightning-playground/api/internal/business/lightning/domain"
	"github.com/Lmare/lightning-playground/api/internal/business/lightning/port"
)

// NodeNotifier publishes node state changes and the follow's outcome on the notification bus.
type NodeNotifier struct{ bus Bus }

func NewNodeNotifier(bus Bus) *NodeNotifier { return &NodeNotifier{bus: bus} }

var _ port.NodeNotifier = (*NodeNotifier)(nil)

// StateChanged tells every client to refresh what shows this node (the list, a blocked panel).
func (n *NodeNotifier) StateChanged(id domain.NodeID) {
	n.publish(Notification{Audience: Audience{Kind: AudienceAll}, Event: EventNodeState, Data: id.String()})
}

// Ready tells the initiator the node can now be used.
func (n *NodeNotifier) Ready(recipient domain.Recipient, id domain.NodeID) {
	n.publish(Notification{Audience: audienceOf(recipient), Event: eventMessage, Level: LevelSuccess,
		Data: fmt.Sprintf("Node %s is ready.", id)})
}

// NotReady tells the initiator the follow ended without a usable node.
func (n *NodeNotifier) NotReady(recipient domain.Recipient, id domain.NodeID) {
	n.publish(Notification{Audience: audienceOf(recipient), Event: eventError, Level: LevelError,
		Data: fmt.Sprintf("Node %s is not ready yet, refresh later.", id)})
}

// publish is best effort: a notification that cannot be published is lost.
func (n *NodeNotifier) publish(notification Notification) {
	if err := n.bus.Publish(notification); err != nil {
		log.Printf("[ERROR] publishing a notification: %v", err)
	}
}
