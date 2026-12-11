package backend

// Readiness is a backend that can say whether it already holds a model, so a
// caller can tell a request that will be answered now from one that has to wait
// for a load and a queue behind it.
//
// A backend that loads models itself need not implement this: Ollama pulls and
// starts a model on the first request and has nothing useful to say before
// that, so the type it does not implement is the answer "do not guess".
type Readiness interface {
	// Ready reports whether id is loaded and answering right now. A model
	// still starting is not ready: there is no process listening on its port
	// yet, only the one being waited for.
	Ready(id string) bool
}

// Ready reports whether this model's llama-server is running. The process is
// recorded only once its check path has answered, so a model that is loading
// reads as not ready for the whole load, which is what the signal needs.
func (b *LlamaCPP) Ready(id string) bool {
	b.mu.Lock()
	e := b.entries[id]
	b.mu.Unlock()
	if e == nil {
		return false
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.proc != nil
}
