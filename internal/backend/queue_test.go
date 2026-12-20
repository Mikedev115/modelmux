package backend

import (
	"context"
	"errors"
	"io"
	"strings"
	"sync"
	"sync/atomic"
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

func TestMakeRoomUnlimitedWithZeroBudgetOrZeroRAM(t *testing.T) {
	ts := fakeServer(t)
	defer ts.Close()
	port := portOf(t, ts.URL)
	fixture := func(t *testing.T, budget int, ramA, ramB int) (*LlamaCPP, *atomic.Int32) {
		t.Helper()
		a := testModel(t, "a")
		a.Port, a.RAMMB = port, ramA
		bm := testModel(t, "b")
		bm.Port, bm.RAMMB = port, ramB
		b := NewLlamaCPP("gpu", "llama-server", time.Hour, 2*time.Second, budget, []config.LlamaModel{a, bm})
		var spawns atomic.Int32
		b.spawn = func(string, []string, []string) (Process, error) {
			spawns.Add(1)
			return newFakeProc(), nil
		}
		return b, &spawns
	}

	t.Run("zero budget", func(t *testing.T) {
		b, spawns := fixture(t, 0, 5000, 5000)
		respA, err := b.OpenChat(context.Background(), "a", []byte(`{"model":"a"}`))
		if err != nil {
			t.Fatal(err)
		}
		defer respA.Body.Close()
		respB, err := b.OpenChat(context.Background(), "b", []byte(`{"model":"b"}`))
		if err != nil {
			t.Fatal(err)
		}
		defer respB.Body.Close()
		if got := spawns.Load(); got != 2 {
			t.Fatalf("spawns = %d, want 2 with no budget", got)
		}
		if used, total := b.Budget(); used != 10000 || total != 0 {
			t.Fatalf("Budget = %d/%d MB, want 10000/0", used, total)
		}
	})

	t.Run("zero ram_mb", func(t *testing.T) {
		b, spawns := fixture(t, 100, 0, 100)
		respA, err := b.OpenChat(context.Background(), "a", []byte(`{"model":"a"}`))
		if err != nil {
			t.Fatal(err)
		}
		defer respA.Body.Close()
		respB, err := b.OpenChat(context.Background(), "b", []byte(`{"model":"b"}`))
		if err != nil {
			t.Fatal(err)
		}
		defer respB.Body.Close()
		if got := spawns.Load(); got != 2 {
			t.Fatalf("spawns = %d, want 2 when ram_mb is 0", got)
		}
		if used, total := b.Budget(); used != 100 || total != 100 {
			t.Fatalf("Budget = %d/%d MB, want 100/100", used, total)
		}
	})
}

func TestMakeRoomBudgetBoundary(t *testing.T) {
	ts := fakeServer(t)
	defer ts.Close()
	port := portOf(t, ts.URL)

	exact := testModel(t, "exact")
	exact.Port, exact.RAMMB = port, 1000
	okBackend := NewLlamaCPP("gpu", "llama-server", time.Hour, 2*time.Second, 1000, []config.LlamaModel{exact})
	okBackend.spawn = func(string, []string, []string) (Process, error) { return newFakeProc(), nil }
	resp, err := okBackend.OpenChat(context.Background(), "exact", []byte(`{}`))
	if err != nil {
		t.Fatalf("model whose ram_mb equals the budget: %v", err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()

	big := testModel(t, "big")
	big.Port, big.RAMMB = port, 1001
	refuse := NewLlamaCPP("gpu", "llama-server", time.Hour, time.Second, 1000, []config.LlamaModel{big})
	var spawned atomic.Bool
	refuse.spawn = func(string, []string, []string) (Process, error) {
		spawned.Store(true)
		return newFakeProc(), nil
	}
	began := time.Now()
	_, err = refuse.OpenChat(context.Background(), "big", []byte(`{}`))
	if !errors.Is(err, ErrNoBudget) {
		t.Fatalf("err = %v, want ErrNoBudget when ram_mb exceeds budget_mb", err)
	}
	if waited := time.Since(began); waited > 500*time.Millisecond {
		t.Fatalf("an over-budget model waited %s, want an immediate refusal", waited)
	}
	if spawned.Load() {
		t.Fatal("an over-budget model was spawned")
	}
}

func TestMakeRoomLRUEvictsOldestLastUsed(t *testing.T) {
	ts := fakeServer(t)
	defer ts.Close()
	port := portOf(t, ts.URL)
	var models []config.LlamaModel
	for _, id := range []string{"a", "b", "c"} {
		m := testModel(t, id)
		m.Port, m.RAMMB = port, 4000
		models = append(models, m)
	}
	b := NewLlamaCPP("gpu", "llama-server", time.Hour, 2*time.Second, 8000, models)
	var mu sync.Mutex
	var procs []*fakeProc
	b.spawn = func(string, []string, []string) (Process, error) {
		p := newFakeProc()
		mu.Lock()
		procs = append(procs, p)
		mu.Unlock()
		return p, nil
	}
	chat := func(id string) {
		t.Helper()
		resp, err := b.OpenChat(context.Background(), id, []byte(`{"model":"`+id+`"}`))
		if err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
	}
	proc := func(i int) *fakeProc {
		mu.Lock()
		defer mu.Unlock()
		if i >= len(procs) {
			t.Fatalf("only %d spawns, want index %d", len(procs), i)
		}
		return procs[i]
	}

	chat("a")
	time.Sleep(30 * time.Millisecond)
	chat("b")
	time.Sleep(30 * time.Millisecond)
	chat("c")
	if len(procs) != 3 {
		t.Fatalf("spawns = %d, want 3", len(procs))
	}
	if !proc(0).killed.Load() || proc(1).killed.Load() || proc(2).killed.Load() {
		t.Fatalf("a killed=%v b killed=%v c killed=%v, want the oldest a evicted", proc(0).killed.Load(), proc(1).killed.Load(), proc(2).killed.Load())
	}

	chat("a")
	if len(procs) != 4 {
		t.Fatalf("spawns = %d, want 4 after requesting a again", len(procs))
	}
	if !proc(1).killed.Load() || proc(2).killed.Load() || proc(3).killed.Load() {
		t.Fatalf("b killed=%v c killed=%v a' killed=%v, want the next oldest b evicted", proc(1).killed.Load(), proc(2).killed.Load(), proc(3).killed.Load())
	}
}

func TestMakeRoomEvictsOnlyModelsWithRAM(t *testing.T) {
	ts := fakeServer(t)
	defer ts.Close()
	port := portOf(t, ts.URL)
	a := testModel(t, "a")
	a.Port, a.RAMMB = port, 0
	bm := testModel(t, "b")
	bm.Port, bm.RAMMB = port, 4000
	c := testModel(t, "c")
	c.Port, c.RAMMB = port, 4000
	b := NewLlamaCPP("gpu", "llama-server", time.Hour, 2*time.Second, 5000, []config.LlamaModel{a, bm, c})
	var mu sync.Mutex
	var procs []*fakeProc
	b.spawn = func(string, []string, []string) (Process, error) {
		p := newFakeProc()
		mu.Lock()
		procs = append(procs, p)
		mu.Unlock()
		return p, nil
	}
	chat := func(id string) {
		t.Helper()
		resp, err := b.OpenChat(context.Background(), id, []byte(`{"model":"`+id+`"}`))
		if err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
	}

	chat("a") // ram 0, resident
	chat("b") // ram 4000
	chat("c") // needs 4000, must evict b (ram > 0), never a (ram 0)
	mu.Lock()
	if len(procs) != 3 {
		t.Fatalf("spawns = %d, want 3", len(procs))
	}
	aProc, bProc, cProc := procs[0], procs[1], procs[2]
	mu.Unlock()
	if aProc.killed.Load() {
		t.Error("a model with ram_mb 0 was evicted")
	}
	if !bProc.killed.Load() {
		t.Error("b was not evicted to make room for c")
	}
	if cProc.killed.Load() {
		t.Error("the newly started c is already dead")
	}
	if used, total := b.Budget(); used != 4000 || total != 5000 {
		t.Fatalf("Budget = %d/%d MB, want 4000/5000 (a holds nothing)", used, total)
	}
}

func TestMakeRoomProtectedModelWaitsForUnload(t *testing.T) {
	ts := fakeServer(t)
	defer ts.Close()
	port := portOf(t, ts.URL)
	pinned := testModel(t, "pinned")
	pinned.Port, pinned.RAMMB, pinned.Protect = port, 1000, true
	other := testModel(t, "other")
	other.Port, other.RAMMB = port, 500
	b := NewLlamaCPP("gpu", "llama-server", time.Hour, 2*time.Second, 1000, []config.LlamaModel{pinned, other})
	var mu sync.Mutex
	var procs []*fakeProc
	b.spawn = func(string, []string, []string) (Process, error) {
		p := newFakeProc()
		mu.Lock()
		procs = append(procs, p)
		mu.Unlock()
		return p, nil
	}
	procCount := func() int {
		mu.Lock()
		defer mu.Unlock()
		return len(procs)
	}

	held, err := b.OpenChat(context.Background(), "pinned", []byte(`{"model":"pinned"}`))
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, held.Body)
	_ = held.Body.Close()

	done := chatInBackground(b, "other")
	time.Sleep(150 * time.Millisecond)
	select {
	case err := <-done:
		t.Fatalf("other started by evicting a protected model: %v", err)
	default:
	}
	if got := b.QueuePosition("other"); got != 1 {
		t.Fatalf("queue position = %d, want 1 while the protected model holds the budget", got)
	}
	if procCount() != 1 {
		t.Fatalf("spawns = %d, want 1 while other waits", procCount())
	}
	mu.Lock()
	pinnedProc := procs[0]
	mu.Unlock()
	if pinnedProc.killed.Load() {
		t.Fatal("the protected model was killed")
	}

	if err := b.Unload("pinned"); err != nil {
		t.Fatalf("Unload(pinned): %v", err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("other after unload: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("other never got the room an operator unload freed")
	}
	if !pinnedProc.killed.Load() || procCount() != 2 {
		t.Fatalf("pinned killed=%v spawns=%d, want pinned stopped and other started", pinnedProc.killed.Load(), procCount())
	}
}

func TestMakeRoomLoadingModelIsNotEvicted(t *testing.T) {
	ts := fakeServer(t)
	defer ts.Close()
	port := portOf(t, ts.URL)
	a := testModel(t, "a")
	a.Port, a.RAMMB = port, 600
	bm := testModel(t, "b")
	bm.Port, bm.RAMMB = port, 600
	b := NewLlamaCPP("gpu", "llama-server", time.Hour, 2*time.Second, 1000, []config.LlamaModel{a, bm})

	var spawns atomic.Int32
	procA := newFakeProc()
	started := make(chan struct{})
	release := make(chan struct{})
	b.spawn = func(string, []string, []string) (Process, error) {
		if spawns.Add(1) == 1 {
			close(started)
			<-release
			return procA, nil
		}
		return newFakeProc(), nil
	}

	aDone := make(chan error, 1)
	go func() {
		resp, err := b.OpenChat(context.Background(), "a", []byte(`{}`))
		if err == nil {
			_, _ = io.Copy(io.Discard, resp.Body)
			err = resp.Body.Close()
		}
		aDone <- err
	}()
	<-started

	bDone := chatInBackground(b, "b")
	time.Sleep(150 * time.Millisecond)
	if got := spawns.Load(); got != 1 {
		t.Fatalf("spawns while a was loading = %d, want 1", got)
	}
	if procA.killed.Load() {
		t.Fatal("a model still loading was evicted")
	}
	select {
	case err := <-bDone:
		t.Fatalf("b started while a was loading: %v", err)
	default:
	}
	if got := b.QueuePosition("b"); got != 1 {
		t.Fatalf("queue position = %d, want 1 while a loads", got)
	}

	close(release)
	select {
	case err := <-aDone:
		if err != nil {
			t.Fatalf("a: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("a never finished starting")
	}
	select {
	case err := <-bDone:
		if err != nil {
			t.Fatalf("b: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("b never started after a released its request")
	}
	if got := spawns.Load(); got != 2 {
		t.Fatalf("spawns = %d, want 2", got)
	}
	if !procA.killed.Load() {
		t.Fatal("a was not evicted once it was idle and b needed the room")
	}
}

func TestMakeRoomWokenWaiterWithoutRoomRequeues(t *testing.T) {
	b := queueFixture(t)
	held, err := b.OpenChat(context.Background(), "a", []byte(`{"model":"a"}`))
	if err != nil {
		t.Fatal(err)
	}
	done := chatInBackground(b, "b")
	time.Sleep(150 * time.Millisecond)
	if got := b.QueuePosition("b"); got != 1 {
		t.Fatalf("queue position = %d, want 1", got)
	}

	// Wake the waiter while a still holds the budget: it has no room and no
	// evictable victim, so it must go back to sleep in the same queue.
	b.notifyRoom()
	time.Sleep(60 * time.Millisecond)
	b.notifyRoom()
	time.Sleep(60 * time.Millisecond)
	select {
	case err := <-done:
		t.Fatalf("b returned after a spurious wake without room: %v", err)
	default:
	}
	if got := b.QueuePosition("b"); got != 1 {
		t.Fatalf("queue position after waking without room = %d, want 1", got)
	}
	b.mu.Lock()
	waiters := len(b.waiters)
	b.mu.Unlock()
	if waiters != 1 {
		t.Fatalf("waiters = %d, want 1 in line", waiters)
	}

	_ = held.Body.Close()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("b after a released: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("b never started after a released")
	}
	if got := b.QueuePosition("b"); got != 0 {
		t.Fatalf("queue position after start = %d, want 0", got)
	}
}

func TestMakeRoomCancelRemovesWaiterAndNextAdvances(t *testing.T) {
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
	defer held.Body.Close()

	ctx, cancel := context.WithCancel(context.Background())
	bDone := make(chan error, 1)
	go func() {
		_, err := b.OpenChat(ctx, "b", []byte(`{"model":"b"}`))
		bDone <- err
	}()
	time.Sleep(80 * time.Millisecond)
	cDone := chatInBackground(b, "c")
	time.Sleep(80 * time.Millisecond)
	if got := b.QueuePosition("b"); got != 1 {
		t.Fatalf("b position = %d, want 1", got)
	}
	if got := b.QueuePosition("c"); got != 2 {
		t.Fatalf("c position = %d, want 2", got)
	}

	cancel()
	select {
	case err := <-bDone:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("b err = %v, want context.Canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("cancelled b did not return")
	}
	if got := b.QueuePosition("b"); got != 0 {
		t.Fatalf("b position after cancel = %d, want 0", got)
	}
	if got := b.QueuePosition("c"); got != 1 {
		t.Fatalf("c position after b left = %d, want 1", got)
	}

	_ = held.Body.Close()
	select {
	case err := <-cDone:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("c never started after a released")
	}
}

func TestMakeRoomImpossibleWaiterDoesNotBlockFittingOne(t *testing.T) {
	ts := fakeServer(t)
	defer ts.Close()
	port := portOf(t, ts.URL)
	mk := func(id string, ram int) config.LlamaModel {
		m := testModel(t, id)
		m.Port, m.RAMMB = port, ram
		return m
	}
	a := mk("a", 600)
	d := mk("d", 400)
	bm := mk("b", 600)
	c := mk("c", 300)
	c.Protect = true
	b := NewLlamaCPP("gpu", "llama-server", time.Hour, 2*time.Second, 1000, []config.LlamaModel{a, d, bm, c})
	b.spawn = func(string, []string, []string) (Process, error) { return newFakeProc(), nil }

	aResp, err := b.OpenChat(context.Background(), "a", []byte(`{"model":"a"}`))
	if err != nil {
		t.Fatal(err)
	}
	defer aResp.Body.Close()
	dResp, err := b.OpenChat(context.Background(), "d", []byte(`{"model":"d"}`))
	if err != nil {
		t.Fatal(err)
	}

	bDone := chatInBackground(b, "b")
	time.Sleep(100 * time.Millisecond)
	cDone := chatInBackground(b, "c")
	time.Sleep(100 * time.Millisecond)
	if got := b.QueuePosition("b"); got != 1 {
		t.Fatalf("b position = %d, want 1", got)
	}
	if got := b.QueuePosition("c"); got != 2 {
		t.Fatalf("c position = %d, want 2", got)
	}

	// Releasing d frees 400 MB: too little for b (600) but enough for c (300).
	_ = dResp.Body.Close()
	select {
	case err := <-cDone:
		if err != nil {
			t.Fatalf("c: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("c did not take the freed room that b could not fit")
	}
	select {
	case err := <-bDone:
		t.Fatalf("b started without enough room: %v", err)
	default:
	}
	if got := b.QueuePosition("b"); got != 1 {
		t.Fatalf("b position = %d, want 1 still queued after c started", got)
	}

	_ = aResp.Body.Close()
	select {
	case err := <-bDone:
		if err != nil {
			t.Fatalf("b after a released: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("b never started after a released")
	}
}

func TestMakeRoomNotifyOnStartFailure(t *testing.T) {
	ts := fakeServer(t)
	defer ts.Close()
	port := portOf(t, ts.URL)
	a := testModel(t, "a")
	a.Port, a.RAMMB = port, 600
	bm := testModel(t, "b")
	bm.Port, bm.RAMMB = port, 600
	b := NewLlamaCPP("gpu", "llama-server", time.Hour, 2*time.Second, 1000, []config.LlamaModel{a, bm})

	var spawns atomic.Int32
	started := make(chan struct{})
	failGate := make(chan struct{})
	b.spawn = func(string, []string, []string) (Process, error) {
		if spawns.Add(1) == 1 {
			close(started)
			<-failGate
			return nil, errors.New("boom")
		}
		return newFakeProc(), nil
	}

	aDone := make(chan error, 1)
	go func() {
		_, err := b.OpenChat(context.Background(), "a", []byte(`{}`))
		aDone <- err
	}()
	<-started
	bDone := chatInBackground(b, "b")
	time.Sleep(100 * time.Millisecond)
	if got := spawns.Load(); got != 1 {
		t.Fatalf("spawns = %d, want 1 while a is starting", got)
	}
	if got := b.QueuePosition("b"); got != 1 {
		t.Fatalf("queue position = %d, want 1 while a is starting", got)
	}

	close(failGate)
	select {
	case err := <-aDone:
		if err == nil || !strings.Contains(err.Error(), "boom") {
			t.Fatalf("a err = %v, want the spawn failure", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("a never returned")
	}
	select {
	case err := <-bDone:
		if err != nil {
			t.Fatalf("b: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("b never started after a failed to start and notified room")
	}
	if got := spawns.Load(); got != 2 {
		t.Fatalf("spawns = %d, want 2", got)
	}
}

func TestBudgetExcludesWaiters(t *testing.T) {
	b := queueFixture(t)
	held, err := b.OpenChat(context.Background(), "a", []byte(`{"model":"a"}`))
	if err != nil {
		t.Fatal(err)
	}
	done := chatInBackground(b, "b")
	time.Sleep(150 * time.Millisecond)
	if got := b.QueuePosition("b"); got != 1 {
		t.Fatalf("queue position = %d, want 1", got)
	}
	if used, total := b.Budget(); used != 600 || total != 1000 {
		t.Fatalf("Budget = %d/%d MB, want 600/1000: a queued model holds nothing", used, total)
	}
	_ = held.Body.Close()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("b never started after a released")
	}
}

func TestIdleStopNotifiesWaiter(t *testing.T) {
	ts := fakeServer(t)
	defer ts.Close()
	port := portOf(t, ts.URL)
	a := testModel(t, "a")
	a.Port, a.RAMMB, a.Protect, a.IdleTimeout = port, 600, true, "300ms"
	bm := testModel(t, "b")
	bm.Port, bm.RAMMB = port, 600
	b := NewLlamaCPP("gpu", "llama-server", time.Hour, 2*time.Second, 1000, []config.LlamaModel{a, bm})
	procA := newFakeProc()
	var mu sync.Mutex
	var next int
	b.spawn = func(string, []string, []string) (Process, error) {
		mu.Lock()
		defer mu.Unlock()
		next++
		if next == 1 {
			return procA, nil
		}
		return newFakeProc(), nil
	}

	held, err := b.OpenChat(context.Background(), "a", []byte(`{"model":"a"}`))
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, held.Body)
	_ = held.Body.Close()

	done := chatInBackground(b, "b")
	time.Sleep(80 * time.Millisecond)
	select {
	case err := <-done:
		t.Fatalf("b started before the protected a idled out: %v", err)
	default:
	}
	if got := b.QueuePosition("b"); got != 1 {
		t.Fatalf("queue position = %d, want 1", got)
	}

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("b: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("b never started after a's idle stop notified room")
	}
	if !procA.killed.Load() {
		t.Fatal("a was not stopped by its idle timeout")
	}
}
