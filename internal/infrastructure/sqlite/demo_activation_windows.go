package sqlite

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"

	"github.com/google/uuid"
)

// ActivateDemoCandidate rechecks the closed original against the backup and
// moves the verified candidate database into place on the original volume.
// This one-time switch requires the demo's observed empty WAL.
func ActivateDemoCandidate(ctx context.Context, activeDir, backupDir, candidateDir, candidateHash string) error {
	if strings.EqualFold(activeDir, backupDir) || strings.EqualFold(activeDir, candidateDir) || strings.EqualFold(backupDir, candidateDir) {
		return errors.New("active, backup and candidate directories must differ")
	}
	permissions, err := currentWorkspacePermissions()
	if err != nil {
		return err
	}
	for _, dir := range []string{activeDir, backupDir, candidateDir} {
		if err := permissions.check(dir, true); err != nil {
			return err
		}
	}
	permissions, activeLock, err := lockDirectory(activeDir)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(activeLock)
	_, candidateLock, err := lockDirectory(candidateDir)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(candidateLock)
	active := filepath.Join(activeDir, "workspace.sqlite")
	backup := filepath.Join(backupDir, "workspace.sqlite")
	candidate := filepath.Join(candidateDir, "workspace.sqlite")
	for _, path := range []string{active, backup, candidate} {
		if err := permissions.checkDatabasePaths(path); err != nil {
			return err
		}
	}
	if err := requireNoSidecars(candidate); err != nil {
		return err
	}
	for _, path := range []string{active, backup} {
		if err := requireDemoEmptyJournal(path); err != nil {
			return err
		}
	}
	activeHash, err := demoFileHash(active)
	if err != nil {
		return err
	}
	if err := verifyDemoHash(backup, activeHash); err != nil {
		return errors.New("active database differs from the original backup")
	}
	staging := filepath.Join(activeDir, "demo-stage-"+uuid.NewString()+".sqlite")
	defer removeStagingDatabase(staging)
	if err := copyDemoFile(candidate, staging); err != nil {
		return err
	}
	if err := verifyDemoHash(staging, candidateHash); err != nil {
		return err
	}
	if err := validateStandaloneDemoCandidate(ctx, staging); err != nil {
		return err
	}
	if err := requireNoSidecars(staging); err != nil {
		return err
	}
	rollback := staging + ".original"
	retainRollback := false
	defer func() {
		if !retainRollback {
			removeStagingDatabase(rollback)
		}
	}()
	if err := copyDemoFile(backup, rollback); err != nil {
		return err
	}
	if err := verifyDemoHash(rollback, activeHash); err != nil {
		return err
	}
	sidecars := []string{}
	restoreSidecars := func() error {
		var restoreErr error
		for _, suffix := range sidecars {
			restoreErr = errors.Join(restoreErr, moveDatabase(rollback+suffix, active+suffix, false))
		}
		retainRollback = restoreErr != nil
		return restoreErr
	}
	for _, suffix := range []string{"-wal", "-shm"} {
		if err := moveDatabase(active+suffix, rollback+suffix, false); err == nil {
			sidecars = append(sidecars, suffix)
		} else if !errors.Is(err, os.ErrNotExist) {
			return errors.Join(err, restoreSidecars())
		}
	}
	if err := moveDatabase(staging, active, true); err != nil {
		return errors.Join(err, restoreSidecars())
	}
	if err := verifyDemoHash(active, candidateHash); err != nil {
		if restoreErr := moveDatabase(rollback, active, true); restoreErr != nil {
			retainRollback = true
			return errors.Join(err, restoreErr)
		}
		return errors.Join(err, restoreSidecars())
	}
	return nil
}

func validateStandaloneDemoCandidate(ctx context.Context, path string) error {
	// This is a sealed, checkpointed candidate copy under our exclusive
	// workspace lock. Inspect the main file without creating new WAL sidecars.
	db, err := sql.Open("sqlite", databaseURL(path, "ro")+"&immutable=1")
	if err != nil {
		return err
	}
	defer db.Close()
	var id, version int
	if err := db.QueryRowContext(ctx, "PRAGMA application_id").Scan(&id); err != nil {
		return err
	}
	if err := db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if schemaVersion != 5 || id != applicationID || version != schemaVersion {
		return errors.New("demo activation requires the verified workspace schema")
	}
	if err := verifyDemoDatabase(ctx, db); err != nil {
		return err
	}
	_, _, err = readWorkspaceKey(ctx, db)
	return err
}

func requireDemoEmptyJournal(path string) error {
	for _, suffix := range []string{"-wal", "-journal"} {
		info, err := os.Stat(path + suffix)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if suffix == "-journal" || info.Size() != 0 {
			return errors.New("demo activation requires an empty WAL and no rollback journal")
		}
	}
	return nil
}

func demoFileHash(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func verifyDemoHash(path, expected string) error {
	digest, err := demoFileHash(path)
	if err != nil {
		return err
	}
	if !strings.EqualFold(digest, expected) {
		return errors.New("demo database SHA-256 differs from the verified hash")
	}
	return nil
}
