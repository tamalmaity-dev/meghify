package db

import (
	// modernc.org/sqlite is a pure-Go sqlite implementation, so the panel stays a
	// single CGO-free binary that cross-compiles to any target.
	_ "modernc.org/sqlite"

	// The pgx stdlib driver is wrapped and registered as "postgres" in
	// postgres.go, which rewrites `?` placeholders to `$n` for the shared
	// repository layer.
)
