package cli

import (
	"bytes"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/Mikedev115/modelmux/internal/config"
)

// hubTimeout bounds one call to a running hub. A read answers from memory and
// an admin write is a probe plus a file write; a hub that takes longer than
// this is not answering.
const hubTimeout = 10 * time.Second

// hubClient talks to a running hub over the routes its page and its clients
// already use. The CLI adds no route of its own.
type hubClient struct {
	base  string
	token string
	http  *http.Client
}

// hubBase is where a command looks for the hub. -url wins; otherwise the
// configuration's own bind, with https when it serves TLS. A wildcard bind is
// reached at loopback, which is the only address this process can call itself
// on.
func hubBase(raw string, cfg *config.Config) (string, error) {
	if raw != "" {
		u, err := url.Parse(raw)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return "", failUsage("%q is not an http(s) URL", raw)
		}
		return strings.TrimRight(raw, "/"), nil
	}
	scheme := "http"
	bind := config.DefaultBind
	if cfg != nil {
		bind = cfg.Bind
		if cfg.TLSCert != "" {
			scheme = "https"
		}
	}
	host, port, err := net.SplitHostPort(bind)
	if err != nil {
		return "", failure{code: "invalid_config", msg: fmt.Sprintf("bind %q: %v", bind, err), exit: exitConfig}
	}
	switch host {
	case "", "0.0.0.0", "::":
		host = "127.0.0.1"
	}
	return scheme + "://" + net.JoinHostPort(host, port), nil
}

// discoverToken finds the credential this machine already holds: the single
// token from token_env first (it counts as admin), then an admin-scoped key,
// then any key at all, which is enough for a read. A token never comes from
// hub.json, only from the environment.
func discoverToken(flagToken string, cfg *config.Config) string {
	if flagToken != "" {
		return flagToken
	}
	if cfg == nil {
		return os.Getenv(config.DefaultTokenEnv)
	}
	tokenEnv := cfg.TokenEnv
	if tokenEnv == "" {
		tokenEnv = config.DefaultTokenEnv
	}
	if v := os.Getenv(tokenEnv); v != "" {
		return v
	}
	for _, k := range cfg.Keys {
		if slices.Contains(k.Scope, "admin") {
			if v := os.Getenv(k.TokenEnv); v != "" {
				return v
			}
		}
	}
	for _, k := range cfg.Keys {
		if v := os.Getenv(k.TokenEnv); v != "" {
			return v
		}
	}
	return ""
}

func newHubClient(base, token string) *hubClient {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	if strings.HasPrefix(base, "https://") && isLoopbackURL(base) {
		// A hub on this machine may hold a self-signed certificate, and the
		// admin CLI is the same machine talking to itself. Nothing beyond
		// loopback is trusted without the system's own check.
		tr.TLSClientConfig = &tls.Config{InsecureSkipVerify: true}
	}
	return &hubClient{base: strings.TrimRight(base, "/"), token: token, http: &http.Client{Timeout: hubTimeout, Transport: tr}}
}

func isLoopbackURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	host := u.Hostname()
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// alive reports whether a hub answers /healthz where this command looks. It is
// the switch between letting the running hub apply a change and writing the
// file for the next start.
func (c *hubClient) alive() bool {
	req, err := http.NewRequest(http.MethodGet, c.base+"/healthz", nil)
	if err != nil {
		return false
	}
	client := &http.Client{Timeout: 2 * time.Second, Transport: c.http.Transport}
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.StatusCode == http.StatusOK
}

// do carries out one call and turns the hub's refusal into a failure a caller
// can branch on: 401 and 403 are auth_required, anything else non-2xx is
// hub_refused, and a connection that never lands is unreachable.
func (c *hubClient) do(method, path string, body any) (json.RawMessage, error) {
	var rdr io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		rdr = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, c.base+path, rdr)
	if err != nil {
		return nil, err
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, failure{code: "unreachable", msg: fmt.Sprintf("cannot reach the hub at %s: %v", c.base, err), exit: exitFailed}
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return nil, failure{code: "unreachable", msg: fmt.Sprintf("reading the hub's answer: %v", err), exit: exitFailed}
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		e := hubError(data)
		return nil, failure{code: "auth_required", msg: e.message(resp.Status), exit: exitAuth}
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		e := hubError(data)
		f := failure{code: "hub_refused", msg: e.message(resp.Status), exit: exitFailed}
		if e.Code != "" {
			f.code = e.Code
		}
		// A configuration the hub refused is the caller's file to fix, not a
		// failed action: it gets the invalid-config exit code.
		if e.Code == "invalid_config" || e.Code == "last_backend" || e.Code == "no_such_backend" {
			f.exit = exitConfig
		}
		return nil, f
	}
	return json.RawMessage(data), nil
}

// hubErr is the error object the hub writes: a code, a type and a sentence.
type hubErr struct {
	Code    string `json:"code"`
	Type    string `json:"type"`
	Message string `json:"message"`
}

func hubError(body []byte) hubErr {
	var e struct {
		Error hubErr `json:"error"`
	}
	if json.Unmarshal(body, &e) == nil {
		return e.Error
	}
	return hubErr{}
}

// message is the hub's own sentence, or the status line when it sent none.
func (e hubErr) message(status string) string {
	if e.Message != "" {
		return e.Message
	}
	return "the hub answered " + status
}

func (c *hubClient) state() (json.RawMessage, error) {
	return c.do(http.MethodGet, "/hub/v1/state", nil)
}

func (c *hubClient) models() (json.RawMessage, error) {
	return c.do(http.MethodGet, "/v1/models", nil)
}

// saveBackend adds or replaces one entry through the route the page writes
// with, so a running hub applies it without a restart.
func (c *hubClient) saveBackend(e config.Entry) error {
	_, err := c.do(http.MethodPost, "/hub/v1/backends", e)
	return err
}

// deleteBackend removes one entry through the page's route.
func (c *hubClient) deleteBackend(kind, name string) error {
	_, err := c.do(http.MethodDelete, "/hub/v1/backends/"+url.PathEscape(kind)+"/"+url.PathEscape(name), nil)
	return err
}

// backendTest is the page's test button: the hub builds the entry and lists
// its models without saving anything.
func (c *hubClient) backendTest(e config.Entry) (json.RawMessage, error) {
	return c.do(http.MethodPost, "/hub/v1/backends/test", e)
}
