package config

import (
	"strings"
	"testing"
)

func TestTokenSaverLoadAcceptsModes(t *testing.T) {
	cases := []struct {
		name string
		body string
		want string
	}{
		{name: "omitted", body: `{"ollama":[{"name":"local"}]}`, want: TokenSaverLossless},
		{name: "off", body: `{"gateway":{"token_saver":"off"},"ollama":[{"name":"local"}]}`, want: TokenSaverOff},
		{name: "lossless", body: `{"gateway":{"token_saver":"lossless"},"ollama":[{"name":"local"}]}`, want: TokenSaverLossless},
		{name: "safe", body: `{"gateway":{"token_saver":"safe"},"ollama":[{"name":"local"}]}`, want: TokenSaverSafe},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, err := Load(write(t, tc.body))
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if got := c.Gateway.TokenSaverMode(); got != tc.want {
				t.Errorf("TokenSaverMode() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestTokenSaverModeNilGateway(t *testing.T) {
	var g *GatewayConfig
	if got := g.TokenSaverMode(); got != TokenSaverLossless {
		t.Errorf("nil GatewayConfig TokenSaverMode() = %q, want %q", got, TokenSaverLossless)
	}
}

func TestTokenSaverLoadRejectsUnknownMode(t *testing.T) {
	_, err := Load(write(t, `{"gateway":{"token_saver":"fast"},"ollama":[{"name":"local"}]}`))
	if err == nil || !strings.Contains(err.Error(), "gateway.token_saver") {
		t.Fatalf("err = %v, want gateway.token_saver error", err)
	}
}

func TestRouteOnEmptyResponseAccepted(t *testing.T) {
	c, err := Load(write(t, `{"ollama":[{"name":"local"}],"routes":[{"model":"r","chain":["local"],"on":["empty_response"]}]}`))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(c.Routes) != 1 || len(c.Routes[0].On) != 1 || c.Routes[0].On[0] != "empty_response" {
		t.Fatalf("routes = %+v, want on [empty_response]", c.Routes)
	}
}

func TestRouteOnRejectsUnknownTrigger(t *testing.T) {
	_, err := Load(write(t, `{"ollama":[{"name":"local"}],"routes":[{"model":"r","chain":["local"],"on":["timeout"]}]}`))
	if err == nil || !strings.Contains(err.Error(), "(start_failed, http_error, empty_response)") {
		t.Fatalf("err = %v, want trigger list with empty_response", err)
	}
}
