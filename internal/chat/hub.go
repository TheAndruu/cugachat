// Package chat runs generations in the background, independent of any HTTP
// request, so a reply keeps streaming (and is saved) even if the phone that
// asked for it locks or loses signal. Clients follow a generation over SSE and
// can reconnect at any time to replay what they missed.
package chat

import (
	"context"
	"sync"
	"sync/atomic"
	"time"
)

// Event is one item in a generation's replayable stream.
type Event struct {
	Type string `json:"type"` // delta | reasoning | tool | title | done | error
	Data any    `json:"data"`
}

type Generation struct {
	ID             string // the assistant message id
	ConversationID string
	UserID         int64

	mu      sync.Mutex
	events  []Event
	done    bool
	changed chan struct{} // closed and replaced on every append
	cancel  context.CancelFunc
}

func (g *Generation) emit(e Event) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.done {
		return
	}
	g.events = append(g.events, e)
	if e.Type == "done" || e.Type == "error" {
		g.done = true
	}
	close(g.changed)
	g.changed = make(chan struct{})
}

// Since returns events from index i onward, whether the generation has
// finished, and a channel that is closed when more events arrive.
func (g *Generation) Since(i int) ([]Event, bool, <-chan struct{}) {
	g.mu.Lock()
	defer g.mu.Unlock()
	var evs []Event
	if i < len(g.events) {
		evs = append(evs, g.events[i:]...)
	}
	return evs, g.done, g.changed
}

func (g *Generation) Cancel() { g.cancel() }

// Hub tracks running and recently finished generations.
type Hub struct {
	mu   sync.Mutex
	gens map[string]*Generation
	wg   sync.WaitGroup
	// shuttingDown distinguishes a server stop (reply marked interrupted)
	// from a user pressing Stop (reply marked stopped).
	shuttingDown atomic.Bool
	// Linger keeps finished generations replayable for late reconnects.
	Linger time.Duration
}

func NewHub() *Hub {
	return &Hub{gens: map[string]*Generation{}, Linger: 2 * time.Minute}
}

func (h *Hub) Get(id string) *Generation {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.gens[id]
}

// Start registers a generation and runs fn in the background with a context
// that is cancelled by Stop, by Shutdown, or after maxDuration.
func (h *Hub) Start(id, convID string, userID int64, maxDuration time.Duration, fn func(ctx context.Context, g *Generation)) *Generation {
	ctx, cancel := context.WithTimeout(context.Background(), maxDuration)
	g := &Generation{ID: id, ConversationID: convID, UserID: userID, changed: make(chan struct{}), cancel: cancel}
	h.mu.Lock()
	h.gens[id] = g
	h.mu.Unlock()
	h.wg.Add(1)
	go func() {
		defer h.wg.Done()
		defer cancel()
		fn(ctx, g)
		g.emit(Event{Type: "done", Data: nil}) // no-op if fn already finished the stream
		time.AfterFunc(h.Linger, func() {
			h.mu.Lock()
			delete(h.gens, id)
			h.mu.Unlock()
		})
	}()
	return g
}

// ActiveForConversation returns running generation ids for a conversation.
func (h *Hub) ActiveForConversation(convID string) []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	var ids []string
	for id, g := range h.gens {
		if g.ConversationID == convID {
			g.mu.Lock()
			done := g.done
			g.mu.Unlock()
			if !done {
				ids = append(ids, id)
			}
		}
	}
	return ids
}

// Shutdown cancels all generations and waits for them to save their state.
func (h *Hub) Shutdown(ctx context.Context) {
	h.shuttingDown.Store(true)
	h.mu.Lock()
	for _, g := range h.gens {
		g.cancel()
	}
	h.mu.Unlock()
	done := make(chan struct{})
	go func() { h.wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-ctx.Done():
	}
}

func (h *Hub) ShuttingDown() bool { return h.shuttingDown.Load() }
