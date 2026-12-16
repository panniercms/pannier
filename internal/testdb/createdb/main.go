// Command createdb makes sure the PostgreSQL database a test run uses exists,
// so `make test-postgres` can point at any running server: the Compose db
// service, a container of your own, or a server installed on the machine.
//
//	go run ./internal/testdb/createdb postgres://pannier:pannier@127.0.0.1:5432/pannier_test?sslmode=disable
//	go run ./internal/testdb/createdb -drop postgres://…/pannier_test_forms?sslmode=disable
//
// It connects to the server's "postgres" database with the same user and
// creates the database named in the URL when it is missing (or, with -drop,
// drops it). Several runs side by side each give their own database name, so
// they never empty each other's tables.
package main

import (
	"context"
	"flag"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
)

// validName is what this command accepts as a database name: letters,
// digits and underscores, so it can be written into SQL as an identifier.
var validName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,62}$`)

func main() {
	drop := flag.Bool("drop", false, "drop the database instead of creating it")
	flag.Parse()
	if flag.NArg() != 1 {
		fmt.Fprintln(os.Stderr, "usage: createdb [-drop] postgres://user:password@host:port/name?sslmode=disable")
		os.Exit(2)
	}
	if err := run(context.Background(), flag.Arg(0), *drop); err != nil {
		fmt.Fprintln(os.Stderr, "createdb:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, raw string, drop bool) error {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") {
		return fmt.Errorf("not a PostgreSQL URL")
	}
	name := strings.TrimPrefix(u.Path, "/")
	if !validName.MatchString(name) {
		return fmt.Errorf("database name %q: use letters, digits and underscores", name)
	}
	if name == "postgres" {
		return fmt.Errorf("refusing to use the server's postgres database for tests")
	}
	admin := *u
	admin.Path = "/postgres"
	conn, err := db.Open(db.Config{URL: admin.String(), Name: "createdb"}, postgres.Driver)
	if err != nil {
		return fmt.Errorf("connect to %s: %w", u.Host, err)
	}
	defer func() { _ = conn.Close() }()
	ctx = conn.Context(ctx)

	rows, err := db.Select[struct {
		N int `db:"n"`
	}](ctx, "select count(*) as n from pg_database where datname = $1", name)
	if err != nil {
		return fmt.Errorf("look up %s: %w", name, err)
	}
	exists := len(rows) == 1 && rows[0].N > 0
	switch {
	case drop && exists:
		if _, err := db.Exec(ctx, `drop database "`+name+`"`); err != nil {
			return fmt.Errorf("drop %s: %w", name, err)
		}
		fmt.Printf("Dropped the database %s.\n", name)
	case !drop && !exists:
		if _, err := db.Exec(ctx, `create database "`+name+`"`); err != nil {
			return fmt.Errorf("create %s: %w", name, err)
		}
		fmt.Printf("Created the database %s.\n", name)
	}
	return nil
}
