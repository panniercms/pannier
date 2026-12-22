package content

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"time"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/forms"
	"github.com/panniercms/pannier/store"
	"github.com/panniercms/pannier/version"
)

// Virus scanning of the files visitors send with forms, with ClamAV
// (ADR 0034, phase 4). Pannier does not scan files itself; this is the
// recipe of docs/forms.md, "Scanning files with ClamAV", as a hook the
// reference app's tests run against a fake clamd.
//
// The hook runs in BeforeWrite, inside the submission's transaction,
// before any file reaches the forms disk. A file clamd finds infected is
// refused on its field, in the visitor's language; when clamd cannot be
// reached or does not answer in time, the submission is kept as spam
// ("scanner unavailable"), so a real person's files wait for an editor
// rather than being lost, and an editor sees why.

// ClamAVHook scans each file of a submission with the clamd at the
// address in CLAMD_ADDRESS, such as unix:/run/clamav/clamd.ctl or
// tcp:127.0.0.1:3310. Without the variable it does nothing.
var ClamAVHook = pannier.Hook{
	Name:        "virus scan",
	Collection:  access.Submissions,
	Ops:         []version.Op{version.Created},
	BeforeWrite: scanFiles,
}

// clamdTimeout bounds the scan of a submission, all its files together: a
// form may take up to 25. On SQLite the transaction holds the write lock
// while the hook runs, so it stays short. A variable for the tests.
var clamdTimeout = 10 * time.Second

func scanFiles(ctx context.Context, e *store.Event) error {
	address := os.Getenv("CLAMD_ADDRESS")
	if address == "" || len(e.Files) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, clamdTimeout)
	defer cancel()
	for _, f := range e.Files {
		found, err := scanFile(ctx, address, f)
		if err != nil {
			// The reason is the editor's to read; it names no file.
			return store.MarkSpam("scanner unavailable")
		}
		if found {
			locale := "en"
			if e.Form != nil && e.Form.Locale != "" {
				locale = e.Form.Locale
			}
			return store.Invalid(f.Field, forms.DefaultMessages.Text([]string{locale, "en"}, forms.MsgFileRefused))
		}
	}
	return nil
}

// scanFile sends f to clamd with INSTREAM and reports whether clamd found
// something in it.
func scanFile(ctx context.Context, address string, f store.SubmittedFile) (bool, error) {
	network, addr, ok := strings.Cut(address, ":")
	if !ok || (network != "unix" && network != "tcp") {
		return false, fmt.Errorf("clamav: CLAMD_ADDRESS is unix:<path> or tcp:<host>:<port>, not %q", address)
	}
	var d net.Dialer
	conn, err := d.DialContext(ctx, network, addr)
	if err != nil {
		return false, err
	}
	defer func() { _ = conn.Close() }()
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	r, err := f.Open()
	if err != nil {
		return false, err
	}
	defer func() { _ = r.Close() }()

	if _, err := io.WriteString(conn, "zINSTREAM\x00"); err != nil {
		return false, err
	}
	buf := make([]byte, 64<<10)
	size := make([]byte, 4)
	for {
		n, err := r.Read(buf)
		if n > 0 {
			binary.BigEndian.PutUint32(size, uint32(n))
			if _, werr := conn.Write(append(size, buf[:n]...)); werr != nil {
				return false, werr
			}
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return false, err
		}
	}
	if _, err := conn.Write([]byte{0, 0, 0, 0}); err != nil {
		return false, err
	}
	reply, err := io.ReadAll(io.LimitReader(conn, 4096))
	if err != nil {
		return false, err
	}
	answer := string(bytes.TrimRight(reply, "\x00\n"))
	switch {
	case strings.HasSuffix(answer, " OK"):
		return false, nil
	case strings.HasSuffix(answer, " FOUND"):
		return true, nil
	}
	return false, fmt.Errorf("clamav: clamd answered %q", answer)
}
