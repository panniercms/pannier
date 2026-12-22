package backup

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/schema"
)

// PostgreSQL is backed up with pg_dump and restored with pg_restore, found
// on PATH. The password goes in PGPASSWORD, never in the arguments, as
// Laravel Go's DB.DumpSchema passes it.

// ToolError says that a PostgreSQL client tool is missing or too old, and
// what to install.
type ToolError struct {
	Tool    string
	Problem string // such as "pg_dump was not found on PATH"
	Fix     string // what to install
}

func (e *ToolError) Error() string { return e.Problem + "; " + e.Fix }

var toolVersion = regexp.MustCompile(`\(PostgreSQL\)\s+(\d+)`)

// ServerMajor returns the major version of the PostgreSQL server, such as 18.
func ServerMajor(ctx context.Context, conn *db.DB) (int, error) {
	var num string
	if err := conn.Pool().QueryRowContext(ctx, "SHOW server_version_num").Scan(&num); err != nil {
		return 0, err
	}
	n, err := strconv.Atoi(num)
	if err != nil {
		return 0, fmt.Errorf("backup: read the server version %q: %w", num, err)
	}
	return n / 10000, nil
}

// CheckTool checks that tool (pg_dump or pg_restore) is on PATH and is at
// least as new as the server, and returns its major version. pg_dump
// refuses to dump a newer server, and pg_restore cannot read the archives
// of a newer pg_dump.
func CheckTool(ctx context.Context, tool string, server int) (int, error) {
	install := fmt.Sprintf("install PostgreSQL %d's client tools (the postgresql-client-%d package on Debian or Ubuntu, postgresql%d-client on Alpine, libpq on Homebrew), or run backups from the image in docs/backups.md", server, server, server)
	path, err := exec.LookPath(tool)
	if err != nil {
		return 0, &ToolError{Tool: tool, Problem: tool + " was not found on PATH", Fix: install}
	}
	out, err := exec.CommandContext(ctx, path, "--version").Output()
	if err != nil {
		return 0, &ToolError{Tool: tool, Problem: fmt.Sprintf("%s --version failed: %v", tool, err), Fix: install}
	}
	m := toolVersion.FindSubmatch(out)
	if m == nil {
		return 0, &ToolError{Tool: tool, Problem: fmt.Sprintf("cannot read the version of %s from %q", tool, strings.TrimSpace(string(out))), Fix: install}
	}
	major, _ := strconv.Atoi(string(m[1]))
	if major < server {
		return major, &ToolError{Tool: tool, Problem: fmt.Sprintf("%s is version %d, older than the PostgreSQL %d server", tool, major, server), Fix: install}
	}
	return major, nil
}

// Dump writes the database at databaseURL to dest in pg_dump's custom
// format, without owners or privileges, so it restores under another user.
// The tables traffic fills again (Traffic) are created empty.
func Dump(ctx context.Context, databaseURL, dest string) error {
	args := []string{"--format=custom", "--no-owner", "--no-privileges", "--file=" + dest}
	for _, table := range Traffic {
		args = append(args, "--exclude-table-data="+table)
	}
	if err := runTool(ctx, "pg_dump", databaseURL, args); err != nil {
		return err
	}
	return os.Chmod(dest, 0o600)
}

// Restore drops every table and view in the connection's schema, then
// loads the dump at file with pg_restore in one transaction. If pg_restore
// fails, its transaction leaves the schema empty; the safety dump taken
// before holds the old data.
func Restore(ctx context.Context, conn *db.DB, databaseURL, file string) error {
	ctx = conn.Context(ctx)
	if err := schema.DropAllTables(ctx); err != nil {
		return fmt.Errorf("backup: drop the current tables: %w", err)
	}
	err := runTool(ctx, "pg_restore", databaseURL, []string{"--single-transaction", "--exit-on-error", "--no-owner", "--no-privileges"}, file)
	// A connection's prepared statements describe the dropped tables;
	// closing the idle ones makes the next query see the restored ones.
	pool := conn.Pool()
	idle := pool.Stats().MaxOpenConnections
	if idle <= 0 {
		idle = 2
	}
	pool.SetMaxIdleConns(0)
	pool.SetMaxIdleConns(idle)
	return err
}

// runTool runs a PostgreSQL client tool against databaseURL with flags,
// then the connection's arguments, then files.
func runTool(ctx context.Context, tool, databaseURL string, flags []string, files ...string) error {
	conn, env, err := connectionArguments(databaseURL)
	if err != nil {
		return err
	}
	path, err := exec.LookPath(tool)
	if err != nil {
		return &ToolError{Tool: tool, Problem: tool + " was not found on PATH", Fix: "install PostgreSQL's client tools"}
	}
	cmd := exec.CommandContext(ctx, path, slices.Concat(flags, conn, files)...)
	cmd.Env = append(os.Environ(), env...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		var exit *exec.ExitError
		if errors.As(err, &exit) && msg != "" {
			return fmt.Errorf("%s failed: %s", tool, msg)
		}
		return fmt.Errorf("%s failed: %w", tool, err)
	}
	return nil
}

// connectionArguments returns the connection arguments of pg_dump and
// pg_restore and their environment, which holds the password, as Laravel
// Go's DB.DumpSchema builds them.
func connectionArguments(databaseURL string) (args, env []string, err error) {
	u, err := url.Parse(databaseURL)
	if err != nil {
		return nil, nil, fmt.Errorf("backup: the database URL is not valid: %w", errors.Unwrap(err))
	}
	query := u.Query()
	user, password := query.Get("user"), query.Get("password")
	if u.User != nil {
		user = u.User.Username()
		if p, ok := u.User.Password(); ok {
			password = p
		}
	}
	for _, kv := range [][2]string{
		{"--dbname", cmp.Or(strings.TrimPrefix(u.Path, "/"), query.Get("dbname"))},
		{"--host", cmp.Or(u.Hostname(), query.Get("host"))},
		{"--port", cmp.Or(u.Port(), query.Get("port"))},
		{"--username", user},
	} {
		if kv[1] != "" {
			args = append(args, kv[0]+"="+kv[1])
		}
	}
	if password != "" {
		env = append(env, "PGPASSWORD="+password)
	}
	if mode := query.Get("sslmode"); mode != "" {
		env = append(env, "PGSSLMODE="+mode)
	}
	return args, env, nil
}
