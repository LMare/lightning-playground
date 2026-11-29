package domain_test

import (
	"testing"

	"github.com/Lmare/lightning-playground/api/internal/business/lightning/domain"
	"github.com/stretchr/testify/assert"
)

// users-admin case 26: what each kind of viewer may access.
func TestViewer_CanAccess(t *testing.T) {
	cases := []struct {
		name   string
		viewer domain.Viewer
		id     domain.NodeID
		want   bool
	}{
		{"admin, any node", domain.AdminViewer(), "lnd-0", true},
		{"admin, another node", domain.AdminViewer(), "lnd-7", true},
		{"node viewer, own node", domain.NodeViewer("lnd-1"), "lnd-1", true},
		{"node viewer, another node", domain.NodeViewer("lnd-1"), "lnd-0", false},
		{"node viewer, id with the own one as prefix", domain.NodeViewer("lnd-1"), "lnd-10", false},
		{"node viewer, empty id", domain.NodeViewer("lnd-1"), "", false},
		{"no node, any node", domain.NoNodeViewer(), "lnd-0", false},
		{"no node, empty id", domain.NoNodeViewer(), "", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			assert.Equal(t, c.want, c.viewer.CanAccess(c.id))
		})
	}
}
