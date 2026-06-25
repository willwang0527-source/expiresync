package web

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"time"

	"github.com/expiresync/internal/engine"
)

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	status := s.engine.GetStatus()
	progress := s.engine.GetProgress()
	lastRun := s.engine.GetLastRun()
	cfg := s.engine.GetConfig()

	// Count records from state DB
	db := s.engine.GetStateDB()
	var backedUp, deleted int64
	if db != nil {
		backedUp, deleted, _ = db.CountRecords()
	}

	resp := map[string]interface{}{
		"status":   status,
		"paused":   s.engine.IsPaused(),
		"schedule": cfg.Scan.Schedule,
		"progress": progress,
		"last_run": lastRun,
		"stats": map[string]int64{
			"backed_up": backedUp,
			"deleted":   deleted,
		},
	}
	writeJSON(w, resp)
}

func (s *Server) handleFiles(w http.ResponseWriter, r *http.Request) {
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	if page < 1 {
		page = 1
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	offset := (page - 1) * limit

	records, total, err := s.state.ListRecords(offset, limit)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	resp := map[string]interface{}{
		"files": records,
		"total": total,
		"page":  page,
		"limit": limit,
	}
	writeJSON(w, resp)
}

func (s *Server) handleRun(w http.ResponseWriter, r *http.Request) {
	if s.engine.GetStatus() == engine.StatusRunning {
		http.Error(w, `{"error":"task already running"}`, http.StatusConflict)
		return
	}
	go s.engine.Run(context.Background())
	writeJSON(w, map[string]string{"message": "backup started"})
}

func (s *Server) handleStop(w http.ResponseWriter, r *http.Request) {
	if s.engine.GetStatus() != engine.StatusRunning {
		http.Error(w, `{"error":"no task running"}`, http.StatusBadRequest)
		return
	}
	s.engine.Stop()
	writeJSON(w, map[string]string{"message": "stop signal sent"})
}

func (s *Server) handleDryRun(w http.ResponseWriter, r *http.Request) {
	if s.engine.GetStatus() == engine.StatusRunning {
		http.Error(w, `{"error":"task already running"}`, http.StatusConflict)
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	files := s.engine.DryRunQuiet(ctx)

	var totalSize int64
	var willDelete int64
	for _, f := range files {
		totalSize += f.Size
		if f.WillDelete {
			willDelete++
		}
	}

	resp := map[string]interface{}{
		"files":       files,
		"total_files": len(files),
		"total_size":  totalSize,
		"will_delete": willDelete,
	}
	writeJSON(w, resp)
}

func (s *Server) handleGetConfig(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.engine.GetConfig())
}

func (s *Server) handlePause(w http.ResponseWriter, r *http.Request) {
	paused := s.engine.IsPaused()
	s.engine.SetPaused(!paused)
	writeJSON(w, map[string]interface{}{
		"paused":  !paused,
		"message": map[bool]string{true: "scheduling paused", false: "scheduling resumed"}[!paused],
	})
}

func (s *Server) handleLogs(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("Access-Control-Allow-Origin", "*")

	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}

	ch := s.logHub.Subscribe()
	defer s.logHub.Unsubscribe(ch)

	for {
		select {
		case msg := <-ch:
			w.Write([]byte("data: " + msg + "\n\n"))
			flusher.Flush()
		case <-r.Context().Done():
			return
		}
	}
}

func writeJSON(w http.ResponseWriter, v interface{}) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}
