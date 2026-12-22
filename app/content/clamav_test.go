package content

import (
	"bytes"
	"io"
	"net"
	"testing"
	"time"

	"github.com/panniercms/pannier/store"
)

type memoryFile struct{ *bytes.Reader }

func (memoryFile) Close() error { return nil }

// The timeout is for all of a submission's files together: a scanner that
// is slow, but answers each file in time, must not hold the submission's
// transaction for as many times as it has files.
func TestScanningEveryFileHasOneTimeout(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer func() { _ = conn.Close() }()
				go func() { _, _ = io.Copy(io.Discard, conn) }()
				time.Sleep(200 * time.Millisecond)
				_, _ = io.WriteString(conn, "stream: OK\x00")
			}()
		}
	}()
	was := clamdTimeout
	clamdTimeout = 500 * time.Millisecond
	t.Cleanup(func() { clamdTimeout = was })
	t.Setenv("CLAMD_ADDRESS", "tcp:"+ln.Addr().String())
	files := func(n int) *store.Event {
		e := &store.Event{}
		for range n {
			e.Files = append(e.Files, store.SubmittedFile{Field: "cv", Open: func() (io.ReadSeekCloser, error) {
				return memoryFile{bytes.NewReader([]byte("%PDF-1.4"))}, nil
			}})
		}
		return e
	}
	if err := scanFiles(t.Context(), files(1)); err != nil {
		t.Fatalf("one file: %v", err)
	}
	start := time.Now()
	err = scanFiles(t.Context(), files(20))
	if took := time.Since(start); err == nil || took > 2*time.Second {
		t.Errorf("20 files took %s, %v; want the scan given up at the timeout", took, err)
	}
}
