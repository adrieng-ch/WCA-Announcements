package httpx

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"

	"wcaannounce/internal/engine"
)

// hub fans the current full state out to every connected display for ONE
// competition. Each subscriber has a small buffered channel; a slow client
// that fills its buffer is dropped rather than blocking the broadcaster.
type hub struct {
	mu     sync.Mutex
	subs   map[chan []byte]struct{}
	closed bool
}

func newHub() *hub { return &hub{subs: map[chan []byte]struct{}{}} }

// A subscriber channel is closed exactly once, by whoever removes it from
// subs (unsubscribe, a slow-consumer drop in broadcast, or close).
func (h *hub) drop(ch chan []byte) {
	if _, ok := h.subs[ch]; ok {
		delete(h.subs, ch)
		close(ch)
	}
}

func (h *hub) subscribe() chan []byte {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		ch := make(chan []byte)
		close(ch)
		return ch
	}
	ch := make(chan []byte, 8)
	h.subs[ch] = struct{}{}
	return ch
}

func (h *hub) unsubscribe(ch chan []byte) {
	h.mu.Lock()
	h.drop(ch)
	h.mu.Unlock()
}

func (h *hub) broadcast(payload []byte) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for ch := range h.subs {
		select {
		case ch <- payload:
		default:
			h.drop(ch) // slow consumer
		}
	}
}

// close ends every open stream (called on server shutdown).
func (h *hub) close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.closed = true
	for ch := range h.subs {
		h.drop(ch)
	}
}

// hubSet holds one hub per competition, created lazily -- several
// competitions can be live at once, each with its own independent set of SSE
// subscribers.
type hubSet struct {
	mu   sync.Mutex
	byID map[string]*hub
}

func newHubSet() *hubSet { return &hubSet{byID: map[string]*hub{}} }

func (hs *hubSet) get(compID string) *hub {
	hs.mu.Lock()
	defer hs.mu.Unlock()
	h, ok := hs.byID[compID]
	if !ok {
		h = newHub()
		hs.byID[compID] = h
	}
	return h
}

func (hs *hubSet) closeAll() {
	hs.mu.Lock()
	defer hs.mu.Unlock()
	for _, h := range hs.byID {
		h.close()
	}
}

// broadcastState computes and pushes fresh full state for one competition.
func (s *Server) broadcastState(ctx context.Context, compID string) {
	st, err := engine.FullStateOf(ctx, s.store, compID, s.lookahead)
	if err != nil {
		slog.ErrorContext(ctx, "broadcast: full state failed", "competition", compID, "err", err)
		return
	}
	b, _ := json.Marshal(st)
	s.hubs.get(compID).broadcast(b)
}

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	compID := chi.URLParam(r, "compID")
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.WriteHeader(http.StatusOK)

	h := s.hubs.get(compID)
	ch := h.subscribe()
	defer h.unsubscribe(ch)

	// initial snapshot
	if st, err := engine.FullStateOf(r.Context(), s.store, compID, s.lookahead); err == nil {
		b, _ := json.Marshal(st)
		writeSSE(w, b)
		flusher.Flush()
	}

	ka := time.NewTicker(15 * time.Second)
	defer ka.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-ka.C:
			if _, err := w.Write([]byte(": keep-alive\n\n")); err != nil {
				return
			}
			flusher.Flush()
		case b, open := <-ch:
			if !open {
				return
			}
			writeSSE(w, b)
			flusher.Flush()
		}
	}
}

func writeSSE(w http.ResponseWriter, payload []byte) {
	_, _ = w.Write([]byte("data: "))
	_, _ = w.Write(payload)
	_, _ = w.Write([]byte("\n\n"))
}
