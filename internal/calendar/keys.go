package calendar

import (
	"context"
	"encoding/base64"
	"fmt"
	"time"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	lschema "go.laravel.com/schema"
)

// The imported calendars' addresses are encrypted with APP_KEY, as the
// webhooks' URLs and the mail settings' secrets are: pannier:reencrypt
// moves them to the current key after a rotation, and pannier:doctor
// reports one that only an old key, or no key, reads.

// Reencrypt encrypts again with the current key every imported calendar's
// address that needs a key of APP_PREVIOUS_KEYS, and returns how many it
// moved and how many no key can read. It reads only the columns the first
// migration made, so it moves the addresses of an installation whose later
// calendar migrations are pending too; only when the imports' table does
// not exist is there nothing to move, and a database that cannot say is an
// error, never a success that moved nothing.
func Reencrypt(ctx context.Context) (moved, unreadable int, err error) {
	ok, err := lschema.HasTable(ctx, ImportsTable)
	if err != nil {
		return 0, 0, fmt.Errorf("calendar: the imported calendars could not be checked: %w", err)
	}
	if !ok {
		return 0, 0, nil
	}
	err = db.Transaction(ctx, func(ctx context.Context) error {
		var rows []struct {
			ID  string `db:"id"`
			URL string `db:"url"`
		}
		if err := db.Table(ImportsTable).Select("id", "url").LockForUpdate().GetInto(ctx, &rows); err != nil {
			return err
		}
		for _, r := range rows {
			if r.URL == "" {
				continue // no address yet
			}
			plain, err := crypt.DecryptString(ctx, r.URL)
			if err != nil {
				unreadable++
				continue
			}
			if !needsPrevious(ctx, r.URL) {
				continue
			}
			sealed, err := crypt.EncryptString(ctx, plain)
			if err != nil {
				return err
			}
			if _, err := db.Table(ImportsTable).WhereEq("id", r.ID).Update(ctx, db.Values{"url": sealed}); err != nil {
				return err
			}
			moved++
		}
		return nil
	})
	return moved, unreadable, err
}

// KeyStates returns the names of the imported calendars whose address
// only a key of APP_PREVIOUS_KEYS reads, and of those no key reads.
func KeyStates(ctx context.Context) (previous, unreadable []string, err error) {
	ok, err := lschema.HasTable(ctx, ImportsTable)
	if err != nil || !ok {
		return nil, nil, err
	}
	var all []struct {
		Name string `db:"name"`
		URL  string `db:"url"`
	}
	if err := db.Table(ImportsTable).Select("name", "url").OrderBy("name").OrderBy("id").GetInto(ctx, &all); err != nil {
		return nil, nil, err
	}
	for _, r := range all {
		if r.URL == "" {
			continue // no address yet
		}
		if _, err := crypt.DecryptString(ctx, r.URL); err != nil {
			unreadable = append(unreadable, r.Name)
		} else if needsPrevious(ctx, r.URL) {
			previous = append(previous, r.Name)
		}
	}
	return previous, unreadable, nil
}

// Failing returns the imported calendars that have failed for FailingFor
// or longer by now, oldest failure first.
func Failing(ctx context.Context, now time.Time) ([]ImportRow, error) {
	if ok, err := ensure(ctx, true); err != nil || !ok {
		return nil, err
	}
	var out []ImportRow
	err := db.Table(ImportsTable).WhereNotNull("failing_since").WhereLe("failing_since", now.Add(-FailingFor).UTC()).
		OrderBy("failing_since").OrderBy("id").GetInto(ctx, &out)
	return out, err
}

// WithoutAddress returns the names of the imported calendars that have no
// address yet, which are never fetched.
func WithoutAddress(ctx context.Context) ([]string, error) {
	if ok, err := ensure(ctx, true); err != nil || !ok {
		return nil, err
	}
	var rows []struct {
		Name string `db:"name"`
	}
	if err := db.Table(ImportsTable).Select("name").WhereEq("url", "").OrderBy("name").OrderBy("id").GetInto(ctx, &rows); err != nil {
		return nil, err
	}
	names := make([]string, len(rows))
	for i, r := range rows {
		names[i] = r.Name
	}
	return names, nil
}

// needsPrevious reports whether only a key of APP_PREVIOUS_KEYS decrypts
// payload.
func needsPrevious(ctx context.Context, payload string) bool {
	enc, err := crypt.From(ctx)
	if err != nil || len(enc.Keys()) < 2 {
		return false
	}
	current, err := crypt.New("base64:"+base64.StdEncoding.EncodeToString(enc.Keys()[0]), enc.Cipher())
	if err != nil {
		return false
	}
	_, err = current.DecryptString(payload)
	return err != nil
}
