package sqlite

import (
	"database/sql"
	"path/filepath"
)

// OpenRaw opens a direct connection to the workspace database in directory for
// tests that must inspect or corrupt rows the repositories never expose. The
// workspace may stay open; the caller closes the returned handle.
func OpenRaw(directory string, readOnly bool) (*sql.DB, error) {
	mode := "rw"
	if readOnly {
		mode = "ro"
	}
	return sql.Open("sqlite", databaseURL(filepath.Join(directory, "workspace.sqlite"), mode))
}
