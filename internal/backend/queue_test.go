package backend

import (
	"context"
	"errors"
	"io"
	"testing"
	"time"

	"github.com/Mikedev115/modelmux/internal/config"
)

// queueFixture is two models of 600 MB under a 1000 MB ceiling on one fake
// server: each fits alone, and neither fits while the other is resident.
func queueFixture(t *testing.T) *LlamaCPP {
	t.Helper()
	ts := fakeServer(t)
	t.Cleanup(ts.Close)
	port := portOf(t, ts.URL)
	a := testModel(t, "a")
	a.Port, a.RAMMB = port, 600
	b := testModel(t, "b")
	b.Port, b.RAMMB = port, 600
	ll := NewLlamaCPP("gpu", "llama-server", time.Hour, 2*time.Second, 1000, []config.LlamaModel{a, b})
	ll.spawn = func(string, []string, []string) (Process, error) { return newFakeProc(), nil }
	return ll
}

// chatInBackground opens a request and closes its body, so the model's count
// drops the moment it returns.
func chatInBackground(b *LlamaCPP, id string) <-chan error {
	done := make(chan error, 1)
	go func() {
		resp, err := b.OpenChat(context.Background(), id, []byte(`{"model":"`+id+`"}`))
		if err == nil {
			_, _ = io.Copy(io.Discard, resp.Body)
			err = resp.Body.Close()
		}
		done <- err
	}()
	return done
}

// A model that cannot fit beside a busy one waits for the request in flight
// instead of being refused over room that is seconds from coming free.
func TestMakeRoomWaitsForBusyModel(t *testing.T) {
	b := queueFixture(t)
	held, err := b.OpenChat(context.Background(), "a", []byte(`{"model":"a"}`))
	if err != nil {
		t.Fatal(err)
	}

	done := chatInBackground(b, "b")

	// 600+600 does not fit while a is streaming, and a is not a victim.
	time.Sleep(150 * time.Millisecond)
	select {
	case err := <-done:
		t.Fatalf("b started while the budget was held: %v", err)
	default:
	}
	if got := b.QueuePosition("b"); got != 1 {
		t.Fatalf("queue position = %d, want 1", got)
	}

	_ = held.Body.Close()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("b did not get the room a released")
	}
	if got := b.QueuePosition("b"); got != 0 {
		t.Fatalf("queue position after start = %d, want 0", got)
	}
}

// A caller that gives up while queued is answered with its own context error
// and leaves the line, so a client timeout cannot hold a place forever.
func TestMakeRoomHonoursContext(t *testing.T) {
	b := queueFixture(t)
	held, err := b.OpenChat(context.Background(), "a", []byte(`{"model":"a"}`))
	if err != nil {
		t.Fatal(err)
	}
	defer held.Body.Close()

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := b.OpenChat(ctx, "b", []byte(`{"model":"b"}`))
		done <- err
	}()

	time.Sleep(150 * time.Millisecond)
	if got := b.QueuePosition("b"); got != 1 {
		t.Fatalf("queue position = %d, want 1", got)
	}
	select {
	case err := <-done:
		t.Fatalf("b did not wait for room: %v", err)
	default:
	}

	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("a cancelled waiter never returned")
	}
	if got := b.QueuePosition("b"); got != 0 {
		t.Fatalf("queue position after cancel = %d, want 0", got)
	}
}

// A queue of more than one entry still drains. Each queued model holds nothing
// yet, so counting its declared size as held would let two waiters each block
// the other for room neither has, and neither would ever start.
func TestMakeRoomDrainsQueueOneModelAtATime(t *testing.T) {
	ts := fakeServer(t)
	defer ts.Close()
	port := portOf(t, ts.URL)
	var models []config.LlamaModel
	for _, id := range []string{"a", "b", "c"} {
		m := testModel(t, id)
		m.Port, m.RAMMB = port, 600
		models = append(models, m)
	}
	b := NewLlamaCPP("gpu", "llama-server", time.Hour, 2*time.Second, 1000, models)
	b.spawn = func(string, []string, []string) (Process, error) { return newFakeProc(), nil }

	held, err := b.OpenChat(context.Background(), "a", []byte(`{"model":"a"}`))
	if err != nil {
		t.Fatal(err)
	}
	bDone := chatInBackground(b, "b")
	time.Sleep(60 * time.Millisecond)
	cDone := chatInBackground(b, "c")
	time.Sleep(100 * time.Millisecond)
	if got := b.QueuePosition("b"); got != 1 {
		t.Fatalf("b position = %d, want 1", got)
	}
	if got := b.QueuePosition("c"); got != 2 {
		t.Fatalf("c position = %d, want 2", got)
	}

	_ = held.Body.Close()
	for _, done := range []<-chan error{bDone, cDone} {
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("a waiter never got room: the queue did not drain")
		}
	}
	if got := b.QueuePosition("b") + b.QueuePosition("c"); got != 0 {
		t.Fatalf("queue positions after start = %d, want 0", got)
	}
}

// A model larger than the whole budget can never fit, so it is refused at once
// rather than queued behind a wait that cannot end.
func TestMakeRoomRefusesImpossibleModel(t *testing.T) {
	m := testModel(t, "big")
	m.Port = 18080
	m.RAMMB = 2000
	b := NewLlamaCPP("gpu", "llama-server", time.Hour, time.Second, 1000, []config.LlamaModel{m})
	b.spawn = func(string, []string, []string) (Process, error) {
		t.Error("a model larger than the budget was spawned")
		return newFakeProc(), nil
	}

	began := time.Now()
	_, err := b.OpenChat(context.Background(), "big", []byte(`{}`))
	if !errors.Is(err, ErrNoBudget) {
		t.Fatalf("err = %v, want ErrNoBudget", err)
	}
	if waited := time.Since(began); waited > 500*time.Millisecond {
		t.Fatalf("an impossible model waited %s", waited)
	}
	if got := b.QueuePosition("big"); got != 0 {
		t.Fatalf("queue position = %d, want 0", got)
	}
}
