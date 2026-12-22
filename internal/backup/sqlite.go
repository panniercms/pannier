package backup

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"go.laravel.com/db"

	"github.com/panniercms/pannier/internal/missingpages"
)

// CopySQLite writes a consistent, compacted copy of the database to dest
// with VACUUM INTO, while the server keeps reading and writing, and checks
// the copy with PRAGMA quick_check.
func CopySQLite(ctx context.Context, conn *db.DB, dest string) error {
	if _, err := conn.Pool().ExecContext(ctx, "VACUUM INTO ?", dest); err != nil {
		return fmt.Errorf("backup: copy the SQLite database: %w", err)
	}
	if err := emptyTraffic(ctx, conn, dest); err != nil {
		return err
	}
	if err := CheckSQLite(ctx, conn, dest); err != nil {
		return err
	}
	return os.Chmod(dest, 0o600)
}

// CheckSQLite runs PRAGMA quick_check on the SQLite file at file, attached
// to a connection of conn, so no other driver is needed.
func CheckSQLite(ctx context.Context, conn *db.DB, file string) error {
	c, err := conn.Pool().Conn(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = c.Close() }()
	if _, err := c.ExecContext(ctx, "ATTACH DATABASE ? AS pannier_check", file); err != nil {
		return fmt.Errorf("backup: open %s: %w", file, err)
	}
	defer func() { _, _ = c.ExecContext(context.WithoutCancel(ctx), "DETACH DATABASE pannier_check") }()
	rows, err := c.QueryContext(ctx, "PRAGMA pannier_check.quick_check")
	if err != nil {
		return fmt.Errorf("backup: check %s: %w", file, err)
	}
	defer func() { _ = rows.Close() }()
	var problems []string
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			return err
		}
		if line != "ok" {
			problems = append(problems, line)
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("backup: check %s: %w", file, err)
	}
	if len(problems) > 0 {
		return fmt.Errorf("backup: %s failed SQLite's integrity check: %s", file, strings.Join(problems, "; "))
	}
	return nil
}

// ErrDatabaseInUse is returned when another process holds the SQLite file
// open, so it cannot be swapped safely.
var ErrDatabaseInUse = errors.New("another process has the SQLite database open (a server, a worker, the scheduler or Litestream); stop it first")

// SwapSQLite puts the checked file restored in place of the live database
// at live. It folds the live database's write-ahead log into it, closes
// every connection of conn, moves it (with any -wal and -shm files) to
// safety, and renames restored into its place. The rename is atomic, and
// conn's next query opens the restored file.
func SwapSQLite(ctx context.Context, conn *db.DB, live, restored, safety string) error {
	pool := conn.Pool()
	var busy, logFrames, checkpointed int
	if err := pool.QueryRowContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)").Scan(&busy, &logFrames, &checkpointed); err != nil {
		return fmt.Errorf("backup: checkpoint the live database: %w", err)
	}
	if busy != 0 {
		return ErrDatabaseInUse
	}

	// Close every connection, so none writes to the old file after the
	// rename, and SQLite removes the -wal and -shm files of the last one.
	idle := pool.Stats().MaxOpenConnections
	if idle <= 0 {
		idle = 2
	}
	pool.SetMaxIdleConns(0)
	defer pool.SetMaxIdleConns(idle)
	if stats := pool.Stats(); stats.InUse > 0 {
		return fmt.Errorf("backup: %d database connection(s) are still in use", stats.InUse)
	}
	if info, err := os.Stat(live + "-wal"); err == nil && info.Size() > 0 {
		return ErrDatabaseInUse
	}

	if err := os.Rename(live, safety); err != nil {
		return fmt.Errorf("backup: move the live database aside: %w", err)
	}
	for _, suffix := range []string{"-wal", "-shm"} {
		if err := os.Rename(live+suffix, safety+suffix); err != nil && !errors.Is(err, os.ErrNotExist) {
			_ = os.Rename(safety, live)
			return fmt.Errorf("backup: move %s aside: %w", live+suffix, err)
		}
	}
	if err := os.Rename(restored, live); err != nil {
		_ = os.Rename(safety, live)
		return fmt.Errorf("backup: put the restored database in place: %w", err)
	}
	return nil
}

// Traffic are the tables a backup leaves empty, since the site's traffic
// fills them again: the log of missing pages (ADR 0033).
var Traffic = []string{missingpages.Table}

// emptyTraffic empties the Traffic tables of the SQLite copy at file, and
// compacts it so their rows are not left in its free pages.
func emptyTraffic(ctx context.Context, conn *db.DB, file string) error {
	c, err := conn.Pool().Conn(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = c.Close() }()
	if _, err := c.ExecContext(ctx, "ATTACH DATABASE ? AS pannier_copy", file); err != nil {
		return fmt.Errorf("backup: open %s: %w", file, err)
	}
	defer func() { _, _ = c.ExecContext(context.WithoutCancel(ctx), "DETACH DATABASE pannier_copy") }()
	emptied := false
	for _, table := range Traffic {
		var n int
		if err := c.QueryRowContext(ctx, "SELECT count(*) FROM pannier_copy.sqlite_master WHERE type = 'table' AND name = ?", table).Scan(&n); err != nil {
			return fmt.Errorf("backup: read %s: %w", file, err)
		}
		if n == 0 {
			continue
		}
		if _, err := c.ExecContext(ctx, `DELETE FROM pannier_copy."`+table+`"`); err != nil {
			return fmt.Errorf("backup: empty %s in the copy: %w", table, err)
		}
		emptied = true
	}
	if emptied {
		if _, err := c.ExecContext(ctx, "VACUUM pannier_copy"); err != nil {
			return fmt.Errorf("backup: compact the copy: %w", err)
		}
	}
	return nil
}
