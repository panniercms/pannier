package tests

import (
	"net/http"
	"sync"
	"testing"
	"time"

	"go.laravel.com/laraveltest"
	"go.laravel.com/webtest"

	"github.com/panniercms/pannier/internal/testkit"
)

// The failure limits take each attempt before checking it, atomically
// (ADR 0038, note of 2026-12-10): a burst of parallel requests gets no more
// tries than the limit, where a check before any of them counted let every
// one through.

// burst sends n requests at once and counts the answers by status.
func burst(n int, send func(i int) *webtest.Response) map[int]int {
	var (
		wg    sync.WaitGroup
		mu    sync.Mutex
		start = make(chan struct{})
		got   = map[int]int{}
	)
	for i := range n {
		wg.Go(func() {
			<-start
			res := send(i)
			mu.Lock()
			got[res.Status]++
			mu.Unlock()
		})
	}
	close(start)
	wg.Wait()
	return got
}

func TestSignInLimitHoldsUnderABurst(t *testing.T) {
	client := newClient(t)
	client.Command("pannier:user edith@example.com --name Edith --role editor --password long-enough-password").AssertSuccessful()
	browsers := make([]*laraveltest.Client, 12)
	for i := range browsers {
		browsers[i] = client.NewBrowser()
	}
	got := burst(len(browsers), func(i int) *webtest.Response {
		return testkit.SignIn(browsers[i], "edith@example.com", "wrong password")
	})
	if got[http.StatusUnprocessableEntity] > 5 || got[http.StatusTooManyRequests] < len(browsers)-5 {
		t.Fatalf("a burst of %d wrong passwords got %v: more than 5 were checked", len(browsers), got)
	}
}

func TestSecondStepLimitHoldsUnderABurst(t *testing.T) {
	client := newClient(t)
	client.TravelTo(totpStart)
	client.Command("pannier:user edith@example.com --name Edith --role editor --password long-enough-password").AssertSuccessful()
	testkit.SignIn(client, "edith@example.com", "long-enough-password")
	setUpTOTP(t, client)
	// Each browser stands at the second step; the limit is per user.
	browsers := make([]*laraveltest.Client, 12)
	for i := range browsers {
		browsers[i] = client.NewBrowser()
		testkit.SignIn(browsers[i], "edith@example.com", "long-enough-password").AssertRedirect("/admin/two-factor")
		client.Travel(13 * time.Second) // the address limit refills between sign-ins
	}
	got := burst(len(browsers), func(i int) *webtest.Response {
		return secondStep(browsers[i], "000000", false)
	})
	if got[http.StatusUnprocessableEntity] > 5 || got[http.StatusTooManyRequests] < len(browsers)-5 {
		t.Fatalf("a burst of %d wrong codes got %v: more than 5 were checked", len(browsers), got)
	}
}

func TestConfirmLimitHoldsUnderABurst(t *testing.T) {
	client := newClient(t)
	client.Command("pannier:user edith@example.com --name Edith --role editor --password long-enough-password").AssertSuccessful()
	testkit.SignIn(client, "edith@example.com", "long-enough-password")
	got := burst(12, func(int) *webtest.Response {
		return client.From("/admin/account").PostJSON("/admin/account/confirm", map[string]any{"password": "wrong password"})
	})
	if got[http.StatusUnprocessableEntity] > 5 || got[http.StatusTooManyRequests] < 12-5 {
		t.Fatalf("a burst of 12 wrong passwords got %v: more than 5 were checked", got)
	}
}
