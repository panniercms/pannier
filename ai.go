package pannier

import (
	"context"
	"fmt"
	"maps"
	"net"
	"net/url"
	"slices"
	"strings"

	laravel "go.laravel.com"

	"github.com/panniercms/pannier/internal/ai"
	"github.com/panniercms/pannier/internal/brand"
	"github.com/panniercms/pannier/internal/doctor"
	"github.com/panniercms/pannier/schema"
)

// AI in the editor (ADR 0053). An administrator turns it on in the admin's
// AI settings with the site's own provider key, and ticks "Use" for the
// roles that should have it; the environment may set the provider, key,
// model and base URL instead (PANNIER_AI_*). See docs/ai.md.

// AIConfig sets what AI in the editor may send, in code only.
type AIConfig struct {
	// Private names the collections whose private fields
	// (schema.Private) may be sent to the AI provider. None by default:
	// private means not for the public, and a provider is closer to the
	// public than to the admin. The admin cannot change it.
	Private []string
}

// checkAIConfig refuses a Config.AI that names a collection the
// application does not have.
func checkAIConfig(reg *schema.Registry, cfg AIConfig) error {
	for _, name := range cfg.Private {
		if reg.Collection(name) == nil {
			return fmt.Errorf("pannier: AI.Private names %q, which is not a collection", name)
		}
	}
	return nil
}

// registerAI makes the AI service, with the environment's locks.
func (g *Pannier) registerAI(app *laravel.Registrar) {
	g.ai = &ai.Service{Store: g.store, Env: ai.ReadEnv(app.Env(), app.Config()), Private: slices.Clone(g.cfg.AI.Private)}
}

// checkAI is pannier:doctor's look at AI (ADR 0053, section 9): whether it
// is on, a saved key that cannot be decrypted, and AI on without HTTPS in
// production, between the browser and the admin or between the server and
// the provider.
func (g *Pannier) checkAI(e *doctor.Env) []doctor.Result {
	if g.ai == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(e.Ctx, e.Wait)
	defer cancel()
	if !ai.Ready(ctx) {
		return []doctor.Result{doctor.OK("ai", "off")}
	}
	s, err := g.ai.Settings(ctx)
	if err != nil {
		return []doctor.Result{doctor.Warn("ai", "could not read the AI settings: "+err.Error(), "run `"+brand.Slug+":migrate`, then run this command again")}
	}
	var results []doctor.Result
	if s.KeyState(ctx) == ai.KeyUnreadable {
		return []doctor.Result{doctor.Fail("ai key", "the saved AI provider key cannot be read with APP_KEY or APP_PREVIOUS_KEYS, so AI is off",
			"enter the key again in Settings → AI, or add the old key to APP_PREVIOUS_KEYS and run `"+brand.Slug+":reencrypt`")}
	}
	if !s.On(ctx) {
		return append(results, doctor.OK("ai", "off: no provider key is set"))
	}
	production := e.Config.App.Env == "production"
	switch {
	case production && !strings.HasPrefix(e.Config.App.URL, "https://"):
		results = append(results, doctor.Warn("ai", "AI is on without HTTPS: the content it sends and the suggestions it returns cross the network readable between browsers and the admin",
			"serve the site over HTTPS and set APP_URL to its https:// address"))
	case production && plainRemote(s.BaseURL):
		results = append(results, doctor.Warn("ai", "AI is on with the provider at "+s.BaseURL+", without HTTPS: the key and the content cross the network readable",
			"use the service's https:// address, or run it on this server"))
	default:
		results = append(results, doctor.OK("ai", "on: %s", s.ModelRef()))
	}
	// A reasoning or speed value from the environment that does not
	// apply: requests run without it, and the administrator should know.
	problems := s.TuningProblems()
	for _, variable := range slices.Sorted(maps.Keys(problems)) {
		results = append(results, doctor.Warn("ai settings", variable+" "+problems[variable], "set "+variable+" to a value that applies, or remove it"))
	}
	return results
}

// plainRemote reports whether base is an http:// address of another
// machine: a local, self-hosted server on this one is fine.
func plainRemote(base string) bool {
	u, err := url.Parse(base)
	if err != nil || u.Scheme != "http" {
		return false
	}
	host := u.Hostname()
	if host == "localhost" {
		return false
	}
	ip := net.ParseIP(host)
	return ip == nil || !ip.IsLoopback()
}
