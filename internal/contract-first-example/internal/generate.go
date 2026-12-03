// Package internal holds the implementation of the access service.
//
// The API contract lives in api/services/access/systems. Run go generate ./... to
// (re)generate the code the systems must implement; see README.md.
package internal

//go:generate go tool openapi generate -systems ../api/services/access/systems -out . -stubs
