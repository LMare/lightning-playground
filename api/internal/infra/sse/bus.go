package sse

// Bus carries a notification to the hubs that serve its audience.
type Bus interface {
	Publish(Notification) error
}

// LocalBus is the in-process bus of a single api instance: it delivers straight to its hub.
type LocalBus struct{ hub *Hub }

func NewLocalBus(hub *Hub) *LocalBus { return &LocalBus{hub: hub} }

var _ Bus = (*LocalBus)(nil)

func (b *LocalBus) Publish(n Notification) error {
	b.hub.Deliver(n)
	return nil
}
