module github.com/doejon/jonson/internal/contract-first-example

go 1.27

tool github.com/doejon/jonson/cmd/openapi

require github.com/doejon/jonson v0.0.0-20261126123746-077cf6089729

require (
	github.com/gorilla/schema v1.4.1 // indirect
	github.com/gorilla/websocket v1.5.3 // indirect
	go.yaml.in/yaml/v4 v4.0.0 // indirect
	golang.org/x/crypto v0.41.0 // indirect
	golang.org/x/sys v0.35.0 // indirect
)

replace github.com/doejon/jonson => ../..
