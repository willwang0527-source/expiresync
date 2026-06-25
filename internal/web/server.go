package web

import (
	"context"
	"embed"
	"io/fs"
	"log/slog"
	"net/http"

	"github.com/expiresync/internal/engine"
	"github.com/expiresync/internal/state"
)

//go:embed all:static
var staticFS embed.FS

// Server is the HTTP server for the Web UI.
type Server struct {
	engine *engine.Engine
	state  *state.DB
	logger *slog.Logger
	mux    *http.ServeMux
	srv    *http.Server
	logHub *LogHub
}

// New creates a new web server.
func New(eng *engine.Engine, stateDB *state.DB, logger *slog.Logger) *Server {
	return NewWithHub(eng, stateDB, logger, NewLogHub())
}

// NewWithHub creates a new web server with a pre-existing LogHub.
// This allows the log hub to be attached to the logger before the server starts.
func NewWithHub(eng *engine.Engine, stateDB *state.DB, logger *slog.Logger, hub *LogHub) *Server {
	s := &Server{
		engine: eng,
		state:  stateDB,
		logger: logger,
		mux:    http.NewServeMux(),
		logHub: hub,
	}
	s.routes()
	return s
}

// Start begins listening on the given address (e.g. ":8080").
func (s *Server) Start(addr string) error {
	s.srv = &http.Server{Addr: addr, Handler: s.mux}
	s.logger.Info("web: starting server", slog.String("addr", addr))
	return s.srv.ListenAndServe()
}

// Shutdown gracefully shuts down the HTTP server.
func (s *Server) Shutdown(ctx context.Context) error {
	return s.srv.Shutdown(ctx)
}

// GetLogHub returns the log hub for external writers to push messages.
func (s *Server) GetLogHub() *LogHub {
	return s.logHub
}

func (s *Server) routes() {
	// API routes
	s.mux.HandleFunc("/api/status", methodGuard("GET", s.handleStatus))
	s.mux.HandleFunc("/api/files", methodGuard("GET", s.handleFiles))
	s.mux.HandleFunc("/api/run", methodGuard("POST", s.handleRun))
	s.mux.HandleFunc("/api/stop", methodGuard("POST", s.handleStop))
	s.mux.HandleFunc("/api/dry-run", methodGuard("POST", s.handleDryRun))
	s.mux.HandleFunc("/api/config", methodGuard("GET", s.handleGetConfig))
	s.mux.HandleFunc("/api/pause", methodGuard("POST", s.handlePause))
	s.mux.HandleFunc("/api/logs", s.handleLogs) // SSE, GET only in practice

	// Static files (embedded)
	staticContent, _ := fs.Sub(staticFS, "static")
	s.mux.Handle("/", http.FileServer(http.FS(staticContent)))
}

// methodGuard wraps a handler to only respond to the specified HTTP method.
func methodGuard(method string, h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != method {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		h(w, r)
	}
}
