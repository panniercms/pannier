package receiver_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/panniercms/pannier/webhooks/receiver"
)

// The test vector of the Standard Webhooks libraries, so Pannier's
// signatures are the ones every library checks.
const (
	vectorSecret    = "whsec_MfKQ9r8GKYqrTwjUPD8ILPZIo2LaLaSw"
	vectorID        = "msg_p5jXN8AQM9LWM0D4loKWxJek"
	vectorTimestamp = 1614265330
	vectorBody      = `{"test": 2432232314}`
	vectorSignature = "v1,g0hM9SsE+OTPJTGt/tmIKtSyZlE3uFJELVlNIOLJ1OE="
)

func headers(id string, ts int64, sig string) http.Header {
	h := http.Header{}
	h.Set(receiver.HeaderID, id)
	h.Set(receiver.HeaderTimestamp, strconv.FormatInt(ts, 10))
	h.Set(receiver.HeaderSignature, sig)
	return h
}

func TestSignMatchesStandardWebhooks(t *testing.T) {
	got, err := receiver.Sign([]string{vectorSecret}, vectorID, vectorTimestamp, []byte(vectorBody))
	if err != nil {
		t.Fatal(err)
	}
	if got != vectorSignature {
		t.Fatalf("Sign = %s, want %s", got, vectorSignature)
	}
	at := time.Unix(vectorTimestamp, 0)
	if err := receiver.Verify(vectorSecret, headers(vectorID, vectorTimestamp, vectorSignature), []byte(vectorBody), at); err != nil {
		t.Fatalf("Verify: %v", err)
	}
}

func TestVerifyRefuses(t *testing.T) {
	secret := receiver.NewSecret()
	other := receiver.NewSecret()
	if !strings.HasPrefix(secret, "whsec_") || secret == other {
		t.Fatalf("NewSecret gave %q and %q", secret, other)
	}
	body := []byte(`{"format":1}`)
	now := time.Unix(1765359667, 0)
	sig, _ := receiver.Sign([]string{secret}, "msg_1", now.Unix(), body)

	cases := []struct {
		name   string
		secret string
		h      http.Header
		body   []byte
		now    time.Time
		want   error
	}{
		{"another secret", other, headers("msg_1", now.Unix(), sig), body, now, receiver.ErrSignature},
		{"a changed body", secret, headers("msg_1", now.Unix(), sig), []byte(`{"format":2}`), now, receiver.ErrSignature},
		{"another id", secret, headers("msg_2", now.Unix(), sig), body, now, receiver.ErrSignature},
		{"too old", secret, headers("msg_1", now.Unix(), sig), body, now.Add(6 * time.Minute), receiver.ErrTooOld},
		{"from the future", secret, headers("msg_1", now.Unix(), sig), body, now.Add(-6 * time.Minute), receiver.ErrTooOld},
		{"no timestamp", secret, http.Header{receiver.HeaderSignature: {sig}}, body, now, receiver.ErrTimestamp},
		{"not a secret", "whsec_***", headers("msg_1", now.Unix(), sig), body, now, receiver.ErrSecret},
		{"another scheme", secret, headers("msg_1", now.Unix(), "v1a,"+sig[3:]), body, now, receiver.ErrSignature},
	}
	for _, c := range cases {
		if err := receiver.Verify(c.secret, c.h, c.body, c.now); !errors.Is(err, c.want) {
			t.Errorf("%s: got %v, want %v", c.name, err, c.want)
		}
	}
	if err := receiver.Verify(secret, headers("msg_1", now.Unix(), sig), body, now.Add(4*time.Minute)); err != nil {
		t.Errorf("within the window: %v", err)
	}
}

// During a rotation the header carries two signatures; either secret
// verifies.
func TestVerifyDuringRotation(t *testing.T) {
	current, previous := receiver.NewSecret(), receiver.NewSecret()
	body := []byte(`{}`)
	now := time.Unix(1765359667, 0)
	sig, err := receiver.Sign([]string{current, previous}, "msg_1", now.Unix(), body)
	if err != nil {
		t.Fatal(err)
	}
	if len(strings.Fields(sig)) != 2 {
		t.Fatalf("want two signatures, got %q", sig)
	}
	for _, s := range []string{current, previous} {
		if err := receiver.Verify(s, headers("msg_1", now.Unix(), sig), body, now); err != nil {
			t.Errorf("Verify with one of the two secrets: %v", err)
		}
	}
}

// The signed example in docs/webhooks.md, which receivers check their code
// against.
func TestDocsExample(t *testing.T) {
	const (
		secret = "whsec_C2FVsBQIhrscChlQIMV+b5sSYspob7oD"
		id     = "msg_0193b5c4-6a10-7f3d-8c22-91a0e6d5f001"
		ts     = 1765359667
		body   = `{"format":1,"id":"0193b5c4-5f2a-7c1e-9a51-3e0f0c1d2b44","type":"record.published","occurred_at":"2026-12-10T09:41:07.512Z","site":"https://example.com","actor":{"kind":"user","id":"0193b5c4-0000-7000-8000-000000000001","name":"Ada Lovelace"},"changeset_id":"0193b5c4-5f2a-7c1e-9a51-3e0f0c1d2b40","data":{"collection":"articles","id":"0193b5c4-1111-7000-8000-000000000002","version":12,"locales":[],"changed_fields":[],"restored_from":null}}`
		want   = "v1,FlAfdptBGCsvTdmE3uOrvQLSqIdLZe0wL61/ccYMWzg="
	)
	if got, _ := receiver.Sign([]string{secret}, id, ts, []byte(body)); got != want {
		t.Fatalf("the docs' example signs as %s, want %s: update docs/webhooks.md", got, want)
	}
	var e receiver.Event
	if err := json.Unmarshal([]byte(body), &e); err != nil || e.Family() != "record" {
		t.Fatalf("decode %v %+v", err, e)
	}
	var d receiver.RecordData
	if err := json.Unmarshal(e.Data, &d); err != nil || d.Version != 12 || d.Collection != "articles" {
		t.Fatalf("data %v %+v", err, d)
	}
}
