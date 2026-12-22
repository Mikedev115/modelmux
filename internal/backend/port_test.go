package backend

import (
	"context"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Mikedev115/modelmux/internal/config"
)

// Most tests here put a fake server on the model's port themselves.
func init() { portFree = func(int) error { return nil } }

func checkPorts(t *testing.T) {
	t.Helper()
	was := portFree
	portFree = checkPortFree
	t.Cleanup(func() { portFree = was })
}

// Every prompt would go to the program that happened to be there.
func TestAPortHeldByAnotherProgramIsNotTakenForTheModel(t *testing.T) {
	checkPorts(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var asked atomic.Int32
	srv := &http.Server{Handler: http.HandlerFunc(func(http.ResponseWriter, *http.Request) { asked.Add(1) })}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })

	m := testModel(t, "m1")
	m.Port = ln.Addr().(*net.TCPAddr).Port
	sp := &spawner{}
	b := NewLlamaCPP("gpu", "llama-server", time.Hour, 5*time.Second, 0, []config.LlamaModel{m})
	b.spawn = sp.spawn
	_, err = b.OpenChat(context.Background(), "m1", []byte(`{"model":"m1"}`))
	if err == nil || !strings.Contains(err.Error(), "held by another program") {
		t.Fatalf("err = %v, want the port named as held", err)
	}
	if asked.Load() != 0 || len(sp.all()) != 0 || b.Ready("m1") {
		t.Fatalf("the other program got %d requests, %d processes were started, ready = %v", asked.Load(), len(sp.all()), b.Ready("m1"))
	}
}

func TestAFreePortPasses(t *testing.T) {
	if err := checkPortFree(freePort(t)); err != nil {
		t.Fatal(err)
	}
}

// The other program can take the port after the check. Its answer must not
// stand in for a llama-server that has already given up.
func TestAnAnswerFromAPortTheProcessNeverGotIsNotReady(t *testing.T) {
	b := NewLlamaCPP("gpu", "llama-server", time.Hour, 5*time.Second, 0, []config.LlamaModel{servedModel(t, "m1")})
	b.spawn = func(string, []string, []string) (Process, error) {
		p := newFakeProc()
		_ = p.Kill()
		return p, nil
	}
	if _, err := b.OpenChat(context.Background(), "m1", []byte(`{"model":"m1"}`)); err == nil || !strings.Contains(err.Error(), "exited while loading") {
		t.Fatalf("err = %v, want the exit reported", err)
	}
}
