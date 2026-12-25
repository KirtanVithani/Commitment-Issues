package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"time"
)

// Progress describes the background analysis.
type Progress struct {
	State    string `json:"state"`
	Done     int    `json:"done"`
	Total    int    `json:"total"`
	Millis   int64  `json:"millis"`
	Message  string `json:"message,omitempty"`
	Revision int64  `json:"revision"`
}

const (
	stateIdle      = "idle"
	stateScanning  = "scanning"
	stateAnalyzing = "analyzing"
	stateReady     = "ready"
	stateFailed    = "failed"
)

type hub struct {
	mu     sync.Mutex
	last   Progress
	subs   map[chan struct{}]struct{}
	closed chan struct{}
	once   sync.Once
}

func newHub() *hub {
	return &hub{last: Progress{State: stateIdle}, subs: make(map[chan struct{}]struct{}), closed: make(chan struct{})}
}

func (h *hub) close() { h.once.Do(func() { close(h.closed) }) }

func (h *hub) update(change func(*Progress)) {
	h.mu.Lock()
	defer h.mu.Unlock()
	change(&h.last)
	for sub := range h.subs {
		select {
		case sub <- struct{}{}:
		default:
		}
	}
}

func (h *hub) current() Progress {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.last
}

func (h *hub) subscribe() chan struct{} {
	h.mu.Lock()
	defer h.mu.Unlock()
	sub := make(chan struct{}, 1)
	sub <- struct{}{}
	h.subs[sub] = struct{}{}
	return sub
}

func (h *hub) unsubscribe(sub chan struct{}) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.subs, sub)
}

// handleEvents streams progress. Slow readers skip intermediate states rather than queueing them.
func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	allowSlowResponse(w)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("X-Accel-Buffering", "no")
	flush := http.NewResponseController(w)
	sub := s.events.subscribe()
	defer s.events.unsubscribe(sub)
	keepAlive := time.NewTicker(25 * time.Second)
	defer keepAlive.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-s.events.closed:
			return
		case <-keepAlive.C:
			if _, err := fmt.Fprint(w, ": keep-alive\n\n"); err != nil {
				return
			}
		case <-sub:
			data, _ := json.Marshal(s.events.current())
			if _, err := fmt.Fprintf(w, "data: %s\n\n", data); err != nil {
				return
			}
			_ = flush.Flush()
			select {
			case <-time.After(60 * time.Millisecond):
			case <-r.Context().Done():
				return
			}
			continue
		}
		_ = flush.Flush()
	}
}

func (s *Server) changed() {
	s.events.update(func(p *Progress) { p.Revision = s.run.Revision() })
}
