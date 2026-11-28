package spike

import (
	"bufio"
	"context"
	"database/sql"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func openWAL(t *testing.T, path string) *sql.DB {
	t.Helper()
	dsn := "file:" + filepath.ToSlash(path) + "?_pragma=journal_mode(WAL)&_pragma=synchronous(FULL)&_pragma=busy_timeout(5000)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(5)
	return db
}

func execute(t *testing.T, db *sql.DB, stmt string, args ...any) {
	t.Helper()
	if _, err := db.Exec(stmt, args...); err != nil {
		t.Fatal(err)
	}
}

func checkPair(t *testing.T, db *sql.DB, want int) {
	t.Helper()
	var a, b int
	var integrity string
	if err := db.QueryRow("SELECT a, b FROM pair").Scan(&a, &b); err != nil || a != want || b != want {
		t.Fatalf("a=%d b=%d want=%d err=%v", a, b, want, err)
	}
	if err := db.QueryRow("PRAGMA integrity_check").Scan(&integrity); err != nil || integrity != "ok" {
		t.Fatalf("integrity=%s err=%v", integrity, err)
	}
}

func TestCrashWriter(t *testing.T) {
	path := os.Getenv("RL_G3_CRASH_DB")
	if path == "" {
		t.Skip("child process only")
	}
	db := openWAL(t, path)
	execute(t, db, "CREATE TABLE pair(a INTEGER, b INTEGER)")
	execute(t, db, "INSERT INTO pair VALUES(7,7)")
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec("UPDATE pair SET a = 8"); err != nil {
		t.Fatal(err)
	}
	fmt.Println("READY committed=7 uncommitted=8")
	time.Sleep(20 * time.Second)
}

func TestKillAndRecoverWAL(t *testing.T) {
	path := filepath.Join(t.TempDir(), "crash.db")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestCrashWriter$")
	cmd.Env = append(os.Environ(), "RL_G3_CRASH_DB="+path)
	output, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	})
	lines := bufio.NewScanner(output)
	if !lines.Scan() || lines.Text() != "READY committed=7 uncommitted=8" {
		t.Fatalf("writer readiness: %q %v", lines.Text(), lines.Err())
	}
	if _, err = os.Stat(path + "-wal"); err != nil {
		t.Fatal(err)
	}
	if err = cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	if err = cmd.Wait(); err == nil {
		t.Fatal("writer exited normally")
	}
	db := openWAL(t, path)
	defer db.Close()
	checkPair(t, db, 7)
	t.Log("killed writer with WAL present; committed pair restored, open transaction discarded, integrity ok")
}

func TestConcurrentReadersAndBackup(t *testing.T) {
	dir := t.TempDir()
	db := openWAL(t, filepath.Join(dir, "primary.db"))
	defer db.Close()
	execute(t, db, "CREATE TABLE pair(a INTEGER, b INTEGER)")
	execute(t, db, "INSERT INTO pair VALUES(0,0)")
	execute(t, db, "CREATE TABLE payload(id INTEGER PRIMARY KEY, value BLOB)")
	execute(t, db, "INSERT INTO payload VALUES(1, zeroblob(4194304))")
	var readers sync.WaitGroup
	readStart := time.Now()
	for range 4 {
		readers.Go(func() {
			for range 200 {
				var a, b int
				if err := db.QueryRow("SELECT a,b FROM pair").Scan(&a, &b); err != nil || a != b {
					t.Errorf("torn read %d %d %v", a, b, err)
					return
				}
			}
		})
	}
	backup := filepath.Join(dir, "backup.db")
	backupDone := make(chan error, 1)
	go func() {
		_, err := db.Exec("VACUUM INTO ?", backup)
		backupDone <- err
	}()
	writeStart := time.Now()
	for next := 1; next <= 200; next++ {
		execute(t, db, "UPDATE pair SET a=?, b=?", next, next)
	}
	writeElapsed := time.Since(writeStart)
	if err := <-backupDone; err != nil {
		t.Fatal(err)
	}
	readers.Wait()
	checkPair(t, db, 200)
	restored, err := sql.Open("sqlite", backup)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	var snapshot, size int
	if err := restored.QueryRow("SELECT a FROM pair").Scan(&snapshot); err != nil || snapshot < 0 || snapshot > 200 {
		t.Fatalf("snapshot=%d %v", snapshot, err)
	}
	checkPair(t, restored, snapshot)
	if err := restored.QueryRow("SELECT length(value) FROM payload").Scan(&size); err != nil || size != 4194304 {
		t.Fatalf("payload=%d %v", size, err)
	}
	t.Logf("200 FULL commits=%v; 800 reads and snapshot restore=%v; restored revision=%d payload=%d", writeElapsed, time.Since(readStart), snapshot, size)
}
