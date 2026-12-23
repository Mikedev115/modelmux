package server

import (
	"net/http"
	"sync"
	"testing"

	"github.com/Mikedev115/modelmux/internal/config"
)

const levelSave = `{"logging":{"level":"info"}}`

func TestSavingASettingDoesNotRefillAKey(t *testing.T) {
	cfg := modelSettingsConfig(t)
	client := config.KeySpec{Name: "client", TokenHash: SHA256Hex("client-tok"), KeyPrefix: "mmx_live_c", Scope: []string{"local"}, RPM: 2, DailyRequests: 5}
	cfg.Keys = []config.KeySpec{adminHashKey("root-tok"), client}
	s := hubServer(t, writeConfig(t, cfg), cfg, nil)
	chat := func() int {
		return doFrom(t, s, "POST", "/v1/chat/completions", "client-tok", `{"model":"no-such-model"}`, loopbackAddr).Code
	}
	save := func(path, body string) {
		t.Helper()
		if rec := doFrom(t, s, "POST", path, "root-tok", body, loopbackAddr); rec.Code != http.StatusOK {
			t.Fatalf("save %s: %d %s", path, rec.Code, rec.Body)
		}
	}
	entry := func() keyEntry {
		e, ok := s.keyFor("client-tok")
		if !ok {
			t.Fatal("the client key is gone")
		}
		return e
	}
	chat()
	chat()
	if code := chat(); code != http.StatusTooManyRequests {
		t.Fatalf("third request got %d, want 429", code)
	}
	entry().day.take()
	save("/hub/v1/gateway", levelSave)
	if code := chat(); code != http.StatusTooManyRequests {
		t.Fatalf("after an unrelated save got %d, want the key to stay at its limit", code)
	}
	if n := entry().day.used(); n != 1 {
		t.Fatalf("today's remote count = %d after a save, want 1", n)
	}
	// A new cap applies at once and still knows what today has used.
	save("/hub/v1/keys", `{"name":"client","token_hash":"`+client.TokenHash+`","key_prefix":"mmx_live_c","scope":["local"],"rpm":60,"daily_requests":3}`)
	if code := chat(); code == http.StatusTooManyRequests {
		t.Fatal("the raised rpm did not apply")
	}
	if e := entry(); e.day.limit != 3 || e.day.used() != 1 {
		t.Fatalf("daily cap = %d used %d, want 3 used 1", e.day.limit, e.day.used())
	}
}

// Run with -race: a save replaces the route table while requests read it.
func TestRoutesAreReadableDuringASave(t *testing.T) {
	cfg := modelSettingsConfig(t)
	s := hubServer(t, writeConfig(t, cfg), cfg, nil)
	var wg sync.WaitGroup
	wg.Go(func() {
		for range 20 {
			doFrom(t, s, "POST", "/hub/v1/routes", "", `{"model":"r","chain":["m1"],"on":[]}`, loopbackAddr)
		}
	})
	wg.Go(func() {
		for range 200 {
			s.route("r")
			doFrom(t, s, "GET", "/hub/v1/state", "", "", loopbackAddr)
		}
	})
	wg.Wait()
}
