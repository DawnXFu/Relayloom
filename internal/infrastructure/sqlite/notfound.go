package sqlite

import (
	"database/sql"
	"errors"
)

// ErrNotFound reports that a requested workspace object does not exist.
// Transport and application layers depend on this repository sentinel instead
// of the SQL driver's own empty-result signal, so they never import
// database/sql to interpret a read failure.
var ErrNotFound = errors.New("workspace: object not found")

// notFound translates the driver's empty-result signal into ErrNotFound and
// leaves every other failure untouched.
func notFound(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return err
}
