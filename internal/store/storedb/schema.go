package storedb

import _ "embed"

// Schema is the sqlc schema for the audit tables.
//
//go:embed schema.sql
var Schema string
