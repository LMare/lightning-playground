package application_test

import (
	"context"
	"testing"

	"github.com/Lmare/lightning-playground/api/internal/business/account/application"
	"github.com/Lmare/lightning-playground/api/internal/business/account/domain"
	"github.com/Lmare/lightning-playground/api/internal/business/account/port"
	"github.com/stretchr/testify/assert"
)

// untouchedAccounts and untouchedNodes panic on any call.
type untouchedAccounts struct{ port.AccountRepository }

type untouchedNodes struct{ port.NodeCatalog }

// users-admin follow-up F6: the use cases refuse anyone but the admin by themselves, whatever the
// router does, before reading or writing anything.
func TestAccountService_IsReservedToTheAdmin(t *testing.T) {
	ctx := context.Background()
	actors := map[string]domain.Principal{
		"user with a node":    {AccountID: "bob-id", Username: "bob", Role: domain.RoleUser, NodeID: "lnd-1"},
		"user without a node": {AccountID: "carol-id", Username: "carol", Role: domain.RoleUser},
		"nobody":              {},
	}
	for name, actor := range actors {
		t.Run(name, func(t *testing.T) {
			// no hasher either: no password is hashed for a refused request
			service := application.NewAccountService(untouchedAccounts{}, nil, fixedClock{now}, untouchedNodes{})

			accounts, err := service.ListAccounts(ctx, actor)
			assert.ErrorIs(t, err, domain.ErrForbidden, "ListAccounts")
			assert.Empty(t, accounts)

			free, err := service.FreeNodes(ctx, actor)
			assert.ErrorIs(t, err, domain.ErrForbidden, "FreeNodes")
			assert.Empty(t, free)

			_, err = service.CreateUser(ctx, actor, "mallory", "some-password", "some-password", "lnd-2")
			assert.ErrorIs(t, err, domain.ErrForbidden, "CreateUser")

			assert.ErrorIs(t, service.AssignNode(ctx, actor, actor.AccountID, "lnd-2"), domain.ErrForbidden, "AssignNode")
		})
	}
}
