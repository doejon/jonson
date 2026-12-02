// Package auth authenticates callers by the X-Account header.
//
// This is a demo: a real service would check a session cookie or a token.
package auth

import (
	"uuid"

	"github.com/doejon/jonson"
	"github.com/doejon/jonson/internal/contract-first-example/internal/store"
)

// Client implements jonson.AuthClient: a caller is authenticated and authorized
// if the X-Account header contains the uuid of an existing account.
type Client struct {
	store *store.Store
}

var _ jonson.AuthClient = (*Client)(nil)

func New(s *store.Store) *Client {
	return &Client{store: s}
}

func (c *Client) IsAuthenticated(ctx *jonson.Context) (*string, error) {
	id, err := uuid.Parse(jonson.RequireHttpRequest(ctx).Header.Get("X-Account"))
	if err != nil || c.store.Account(id) == nil {
		return nil, nil
	}
	s := id.String()
	return &s, nil
}

func (c *Client) IsAuthorized(ctx *jonson.Context) (*string, error) {
	return c.IsAuthenticated(ctx)
}
