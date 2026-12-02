// Package store is a small in-memory database, provided to the systems by the jonson factory.
package store

//go:generate go run github.com/doejon/jonson/cmd/generate

import (
	"sort"
	"sync"
	"uuid"

	"github.com/doejon/jonson"
)

// AdminUuid is the account that exists from the start, so the first accounts and roles can be created.
var AdminUuid = uuid.MustParse("00000000-0000-4000-8000-000000000001")

type Account struct {
	Uuid, CreatedByUuid uuid.UUID
	Email, DisplayName  string
	CreatedTs           int64
}

type Role struct {
	Uuid, CreatedByUuid uuid.UUID
	Name                string
	Permissions         []string
	NeedsApproval       bool
	CreatedTs           int64
}

type Assignment struct {
	RoleUuid, AccountUuid uuid.UUID
	// ValidFromDatetime is empty if the assignment is valid immediately
	ValidFromDatetime  string
	ValidUntilDatetime string
}

// Store keeps accounts, roles and assignments in memory.
//
// @generate
type Store struct {
	mu          sync.Mutex
	accounts    map[uuid.UUID]*Account
	roles       map[uuid.UUID]*Role
	assignments []*Assignment
}

func New() *Store {
	return &Store{
		accounts: map[uuid.UUID]*Account{AdminUuid: {Uuid: AdminUuid, Email: "admin@example.com", DisplayName: "Admin", CreatedByUuid: AdminUuid}},
		roles:    map[uuid.UUID]*Role{},
	}
}

// Provider provides the store to the systems, see jonson.Factory.
type Provider struct {
	store *Store
}

func NewProvider(s *Store) *Provider {
	return &Provider{store: s}
}

func (p *Provider) NewStore(ctx *jonson.Context) *Store {
	return p.store
}

func (s *Store) CreateAccount(email, displayName string, createdBy uuid.UUID, ts int64) *Account {
	s.mu.Lock()
	defer s.mu.Unlock()
	a := &Account{Uuid: uuid.New(), Email: email, DisplayName: displayName, CreatedByUuid: createdBy, CreatedTs: ts}
	s.accounts[a.Uuid] = a
	return a
}

// Account returns nil in case the account does not exist
func (s *Store) Account(id uuid.UUID) *Account {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.accounts[id]
}

func (s *Store) CreateRole(name string, permissions []string, needsApproval bool, createdBy uuid.UUID, ts int64) *Role {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := &Role{Uuid: uuid.New(), Name: name, Permissions: permissions, NeedsApproval: needsApproval, CreatedByUuid: createdBy, CreatedTs: ts}
	s.roles[r.Uuid] = r
	return r
}

// Role returns nil in case the role does not exist
func (s *Store) Role(id uuid.UUID) *Role {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.roles[id]
}

// Assign returns false in case the role is already assigned to the account
func (s *Store) Assign(a *Assignment) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, x := range s.assignments {
		if x.RoleUuid == a.RoleUuid && x.AccountUuid == a.AccountUuid {
			return false
		}
	}
	s.assignments = append(s.assignments, a)
	return true
}

// Assignments returns the assignments of a role, ordered by account
func (s *Store) Assignments(roleUuid uuid.UUID) []*Assignment {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []*Assignment
	for _, a := range s.assignments {
		if a.RoleUuid == roleUuid {
			out = append(out, a)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].AccountUuid.Compare(out[j].AccountUuid) < 0 })
	return out
}
