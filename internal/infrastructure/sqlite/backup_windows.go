package sqlite

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

const (
	backupMagic   = "RLBK\x01"
	maxBackupSize = 1 << 30
)

// Backup writes a consistent snapshot of the database, including the sealed
// workspace key and all committed records, to a writer owned by the host.
func (w *Workspace) Backup(ctx context.Context, out io.Writer) error {
	staging, err := os.CreateTemp(w.directory, "backup-*.sqlite")
	if err != nil {
		return err
	}
	name := staging.Name()
	defer removeStagingDatabase(name)
	if err := staging.Close(); err != nil {
		return err
	}
	if _, err := w.db.ExecContext(ctx, `VACUUM INTO ?`, name); err != nil {
		return err
	}
	file, err := os.Open(name)
	if err != nil {
		return err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return err
	}
	if info.Size() > maxBackupSize {
		return errors.New("workspace exceeds backup size limit")
	}
	if _, err := io.WriteString(out, backupMagic); err != nil {
		return err
	}
	if err := binary.Write(out, binary.BigEndian, uint64(info.Size())); err != nil {
		return err
	}
	digest := sha256.New()
	if _, err := io.CopyN(io.MultiWriter(out, digest), file, info.Size()); err != nil {
		return err
	}
	_, err = out.Write(digest.Sum(nil))
	return err
}

// RestoreWorkspace replaces a closed workspace under its instance lock.
// A failed candidate check leaves the current database in place.
func RestoreWorkspace(ctx context.Context, directory string, in io.Reader) error {
	permissions, lock, err := lockDirectory(directory)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(lock)
	path := filepath.Join(directory, "workspace.sqlite")
	if err := permissions.checkDatabasePaths(path); err != nil {
		return err
	}
	staging, err := os.CreateTemp(directory, "restore-*.sqlite")
	if err != nil {
		return err
	}
	name := staging.Name()
	defer removeStagingDatabase(name)
	err = readBackup(in, staging)
	closeErr := staging.Close()
	if err := errors.Join(err, closeErr); err != nil {
		return err
	}
	if err := validateBackup(ctx, name); err != nil {
		return err
	}
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		if err := requireNoSidecars(path); err != nil {
			return err
		}
		return moveDatabase(name, path, false)
	} else if err != nil {
		return err
	}
	db, _, _, err := openLockedWorkspace(ctx, path, permissions)
	if err != nil {
		return err
	}
	var busy, frames, checkpointed int
	err = db.QueryRowContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`).Scan(&busy, &frames, &checkpointed)
	if err := errors.Join(err, db.Close()); err != nil {
		return err
	}
	if busy != 0 || frames != checkpointed {
		return errors.New("current workspace could not be checkpointed")
	}
	if err := requireNoSidecars(path); err != nil {
		return err
	}
	return moveDatabase(name, path, true)
}

func readBackup(in io.Reader, out *os.File) error {
	var magic [len(backupMagic)]byte
	if _, err := io.ReadFull(in, magic[:]); err != nil {
		return err
	}
	if string(magic[:]) != backupMagic {
		return errors.New("unsupported workspace backup")
	}
	var size uint64
	if err := binary.Read(in, binary.BigEndian, &size); err != nil {
		return err
	}
	if size == 0 || size > maxBackupSize {
		return errors.New("invalid workspace backup size")
	}
	digest := sha256.New()
	if _, err := io.CopyN(io.MultiWriter(out, digest), in, int64(size)); err != nil {
		return err
	}
	var expected [sha256.Size]byte
	if _, err := io.ReadFull(in, expected[:]); err != nil {
		return err
	}
	if [sha256.Size]byte(digest.Sum(nil)) != expected {
		return errors.New("workspace backup checksum mismatch")
	}
	var extra [1]byte
	if _, err := io.ReadFull(in, extra[:]); err != io.EOF {
		return errors.New("workspace backup has trailing data or could not be read")
	}
	return out.Sync()
}

func validateBackup(ctx context.Context, path string) error {
	if err := checkVersion(ctx, path); err != nil {
		return err
	}
	db, err := sql.Open("sqlite", databaseURL(path, "ro"))
	if err != nil {
		return err
	}
	defer db.Close()
	var integrity string
	if err := db.QueryRowContext(ctx, `PRAGMA integrity_check`).Scan(&integrity); err != nil {
		return err
	}
	if integrity != "ok" {
		return errors.New("workspace backup integrity check failed")
	}
	rows, err := db.QueryContext(ctx, `PRAGMA foreign_key_check`)
	if err != nil {
		return err
	}
	defer rows.Close()
	if rows.Next() {
		return errors.New("workspace backup has invalid references")
	}
	if err := rows.Err(); err != nil {
		return err
	}
	_, _, err = readWorkspaceKey(ctx, db)
	return err
}

func requireNoSidecars(path string) error {
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		if _, err := os.Lstat(path + suffix); !errors.Is(err, os.ErrNotExist) {
			return errors.New("workspace database has an unresolved journal")
		}
	}
	return nil
}

func removeStagingDatabase(path string) {
	for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
		_ = os.Remove(path + suffix)
	}
}

func moveDatabase(from, to string, replace bool) error {
	source, err := windows.UTF16PtrFromString(from)
	if err != nil {
		return err
	}
	destination, err := windows.UTF16PtrFromString(to)
	if err != nil {
		return err
	}
	flags := uint32(windows.MOVEFILE_WRITE_THROUGH)
	if replace {
		flags |= windows.MOVEFILE_REPLACE_EXISTING
	}
	return windows.MoveFileEx(source, destination, flags)
}
