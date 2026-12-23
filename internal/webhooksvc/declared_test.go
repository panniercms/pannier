package webhooksvc

import (
	"strings"
	"testing"

	"go.laravel.com/config"

	"github.com/panniercms/pannier/webhooks/receiver"
)

// A declared webhook whose secret, URL or header is not in the
// environment, or would not do, stops the application from starting.
func TestResolveDeclaredNeedsTheEnvironment(t *testing.T) {
	secret := receiver.NewSecret()
	d := Declared{Name: "CDN", URLEnv: "CDN_URL", Events: []string{"record.*"}, SecretEnv: "CDN_SECRET", HeaderEnv: map[string]string{"Authorization": "CDN_AUTH"}}
	full := map[string]string{"CDN_URL": "https://cdn.example/purge?token=x", "CDN_SECRET": secret, "CDN_AUTH": "Bearer y"}
	cases := map[string]struct {
		drop, set, want string
		value           string
	}{
		"no secret":    {drop: "CDN_SECRET", want: "CDN_SECRET, which is not set"},
		"bad secret":   {set: "CDN_SECRET", value: "hunter2", want: "does not hold a whsec_ secret"},
		"short secret": {set: "CDN_SECRET", value: "whsec_c2hvcnQ=", want: "does not hold a whsec_ secret"},
		"no url":       {drop: "CDN_URL", want: "CDN_URL, which is not set"},
		"http url":     {set: "CDN_URL", value: "http://cdn.example/purge", want: "refuses (scheme)"},
		"private url":  {set: "CDN_URL", value: "https://127.0.0.1/purge", want: "refuses (address)"},
		"no header":    {drop: "CDN_AUTH", want: "CDN_AUTH, which is not set"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			vars := map[string]string{}
			for k, v := range full {
				vars[k] = v
			}
			delete(vars, c.drop)
			if c.set != "" {
				vars[c.set] = c.value
			}
			_, err := resolveDeclared([]Declared{d}, config.NewEnv(vars), false)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("resolve: %v, want %q", err, c.want)
			}
		})
	}
	got, err := resolveDeclared([]Declared{d}, config.NewEnv(full), false)
	if err != nil || len(got) != 1 || got[0].secret != secret || got[0].in.URL != full["CDN_URL"] || got[0].in.ReadsAs != "public" ||
		len(got[0].in.Headers) != 1 || got[0].in.Headers[0].Value != "Bearer y" {
		t.Fatalf("resolve %+v %v", got, err)
	}
}
