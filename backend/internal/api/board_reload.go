package api

import (
	"net/http"
	"sync/atomic"
	"time"

	"github.com/sanedidi/unitedmfl/backend/internal/httpx"
)

// Remote reload of the stadium screens (/tablo). Every open screen asks
// GET /board/reload each 3 s; the Live-pult bot moves the stamp and the screens
// that see a newer one than at their start reload the page. A separate poll, not
// the SSE stream: the stream exists only while a match is followed, and a stuck
// stream is one of the reasons to reload. Kept in memory: after an API restart
// the stamp is 0, which no screen takes for a newer one.
type boardReload struct {
	stamp atomic.Int64 // unix ms of the last reload request
	seen  atomic.Int64 // unix ms of the last poll of any screen
}

// boardSeenWindow: a screen that polled within it is on (a few missed polls are fine).
const boardSeenWindow = 12 * time.Second

func (s *Server) publicBoardReload(w http.ResponseWriter, r *http.Request) {
	s.reload.seen.Store(time.Now().UnixMilli())
	w.Header().Set("Cache-Control", "no-store")
	httpx.JSON(w, http.StatusOK, map[string]any{"reload": s.reload.stamp.Load()})
}

// requestBoardReload: online tells whether any screen is open right now.
func (s *Server) requestBoardReload(w http.ResponseWriter, r *http.Request) {
	now := time.Now()
	s.reload.stamp.Store(now.UnixMilli())
	s.audit(r, "board_reload", "board", 0, nil)
	online := now.UnixMilli()-s.reload.seen.Load() < boardSeenWindow.Milliseconds()
	httpx.JSON(w, http.StatusOK, map[string]any{"online": online})
}
