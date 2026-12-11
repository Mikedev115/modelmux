package backend

import (
	"context"
	"testing"
	"time"

	"github.com/Mikedev115/modelmux/internal/config"
)

// A model is ready only once its process is up: a model that is starting is
// exactly the case the loading signal exists for, and calling it ready would
// leave the client waiting on a silent socket again.
func TestLlamaCPPReady(t *testing.T) {
	ts := fakeServer(t)
	t.Cleanup(ts.Close)
	m := testModel(t, "a")
	m.Port = portOf(t, ts.URL)
	b := NewLlamaCPP("gpu", "llama-server", time.Hour, 2*time.Second, 0, []config.LlamaModel{m})

	if b.Ready("a") {
		t.Fatal("a model with no process reads as ready")
	}
	if b.Ready("absent") {
		t.Fatal("an unknown id reads as ready")
	}

	started := make(chan struct{})
	release := make(chan struct{})
	b.spawn = func(string, []string, []string) (Process, error) {
		close(started)
		<-release
		return newFakeProc(), nil
	}
	done := make(chan error, 1)
	go func() {
		resp, err := b.OpenChat(context.Background(), "a", []byte(`{"model":"a"}`))
		if err == nil {
			err = resp.Body.Close()
		}
		done <- err
	}()

	<-started
	if b.Ready("a") {
		t.Fatal("a model that is still starting reads as ready")
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if !b.Ready("a") {
		t.Fatal("a model whose process is up reads as not ready")
	}
}
