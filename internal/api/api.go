// Package api exposes a small JSON HTTP API plus health and Prometheus
// endpoints. It is entirely optional; drydock works fine without it.
package api

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/sasho132/drydock/internal/config"
	"github.com/sasho132/drydock/internal/engine"
	"github.com/sasho132/drydock/internal/metrics"
	"github.com/sasho132/drydock/internal/state"
	"github.com/sasho132/drydock/internal/ui"
	"github.com/sasho132/drydock/internal/version"
)

// Service is the subset of the engine the API needs.
type Service interface {
	Ready(ctx context.Context) error
	Containers(ctx context.Context) ([]engine.ContainerView, error)
	History(limit int) []state.Entry
	Pending() []state.Pending
	Run(ctx context.Context, opts engine.Options) (*engine.Report, error)
	Rollback(ctx context.Context, name string) (engine.Outcome, error)
	StartJob(kind engine.JobKind, opts engine.Options, container string) (engine.Job, error)
	Job(id string) (engine.Job, bool)
	Jobs(limit int) []engine.Job
	Metrics() *metrics.Registry
}

// Server serves the drydock HTTP API.
type Server struct {
	engine  Service
	metrics *metrics.Registry
	token   string
	// uiAuth is true when a dashboard password is configured.
	uiAuth  bool
	ui      *ui.Server // nil when the dashboard is not served
	log     *slog.Logger
	mux     *http.ServeMux
	started time.Time
}

// New builds a server. Mutating API routes require cfg.API.Token and are
// disabled without one; see readable for the rest. The embedded dashboard is
// mounted at "/" when enabled.
func New(eng Service, cfg *config.Config, log *slog.Logger) *Server {
	if log == nil {
		log = slog.Default()
	}
	s := &Server{
		engine:  eng,
		metrics: eng.Metrics(),
		token:   cfg.API.Token,
		uiAuth:  cfg.API.UI.AuthEnabled(),
		log:     log,
		mux:     http.NewServeMux(),
		started: time.Now(),
	}
	s.routes()

	if cfg.API.UI.Enabled {
		// The dashboard needs the job API. Production always satisfies this;
		// lightweight test doubles may not, so fail soft rather than panicking.
		if uiSvc, ok := eng.(ui.Service); ok {
			s.ui = ui.New(uiSvc, cfg, log)
			s.mux.Handle("/", s.ui.Handler())
		} else {
			log.Warn("dashboard enabled but the engine does not provide the UI service")
		}
	}
	return s
}

// Handler returns the root handler.
func (s *Server) Handler() http.Handler {
	return s.logRequests(s.mux)
}

func (s *Server) routes() {
	s.mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		writeText(w, http.StatusOK, "ok\n")
	})
	s.mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		if err := s.engine.Ready(ctx); err != nil {
			writeError(w, http.StatusServiceUnavailable, "docker daemon unavailable: "+err.Error())
			return
		}
		writeText(w, http.StatusOK, "ready\n")
	})
	s.mux.HandleFunc("GET /metrics", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		s.metrics.WritePrometheus(w)
	})

	s.mux.HandleFunc("GET /v1/version", s.readable(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{
			"version": version.Version,
			"commit":  version.Commit,
			"build":   version.Date,
			"uptime":  time.Since(s.started).Round(time.Second).String(),
		})
	}))

	s.mux.HandleFunc("GET /v1/containers", s.readable(func(w http.ResponseWriter, r *http.Request) {
		views, err := s.engine.Containers(r.Context())
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"containers": views})
	}))

	s.mux.HandleFunc("GET /v1/history", s.readable(func(w http.ResponseWriter, r *http.Request) {
		limit := 50
		if v := r.URL.Query().Get("limit"); v != "" {
			if _, err := fmt.Sscanf(v, "%d", &limit); err != nil {
				writeError(w, http.StatusBadRequest, "invalid limit")
				return
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{"history": withoutSnapshots(s.engine.History(limit))})
	}))

	s.mux.HandleFunc("GET /v1/pending", s.readable(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"pending": s.engine.Pending()})
	}))

	s.mux.HandleFunc("POST /v1/jobs", s.authorized(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Kind       string   `json:"kind"`
			Container  string   `json:"container"`
			Containers []string `json:"containers"`
			DryRun     bool     `json:"dry_run"`
			Force      bool     `json:"force"`
		}
		if err := decodeOptional(w, r, &body); err != nil {
			writeError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
			return
		}
		kind := engine.JobKind(body.Kind)
		if kind == "" {
			kind = engine.JobUpdate
		}
		only := body.Containers
		if len(only) == 0 && body.Container != "" {
			only = []string{body.Container}
		}
		job, err := s.engine.StartJob(kind, engine.Options{Only: only, DryRun: body.DryRun, Force: body.Force}, body.Container)
		if err != nil {
			code := http.StatusBadRequest
			switch {
			case errors.Is(err, engine.ErrJobBusy):
				code = http.StatusConflict
			case errors.Is(err, engine.ErrShuttingDown):
				code = http.StatusServiceUnavailable
			}
			writeError(w, code, err.Error())
			return
		}
		writeJSON(w, http.StatusAccepted, job)
	}))

	s.mux.HandleFunc("GET /v1/jobs", s.readable(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"jobs": s.engine.Jobs(50)})
	}))

	s.mux.HandleFunc("GET /v1/jobs/{id}", s.readable(func(w http.ResponseWriter, r *http.Request) {
		job, ok := s.engine.Job(r.PathValue("id"))
		if !ok {
			writeError(w, http.StatusNotFound, "job not found")
			return
		}
		writeJSON(w, http.StatusOK, job)
	}))

	s.mux.HandleFunc("POST /v1/check", s.authorized(func(w http.ResponseWriter, r *http.Request) {
		report, err := s.engine.Run(r.Context(), engine.Options{CheckOnly: true, Only: queryOnly(r)})
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, report)
	}))

	s.mux.HandleFunc("POST /v1/update", s.authorized(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Containers []string `json:"containers"`
			DryRun     bool     `json:"dry_run"`
			Force      bool     `json:"force"`
		}
		if err := decodeOptional(w, r, &body); err != nil {
			writeError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
			return
		}
		only := body.Containers
		if len(only) == 0 {
			only = queryOnly(r)
		}
		report, err := s.engine.Run(r.Context(), engine.Options{Only: only, DryRun: body.DryRun, Force: body.Force})
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, report)
	}))

	s.mux.HandleFunc("POST /v1/rollback", s.authorized(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Container string `json:"container"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body); err != nil {
			writeError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
			return
		}
		if body.Container == "" {
			writeError(w, http.StatusBadRequest, "container is required")
			return
		}
		outcome, err := s.engine.Rollback(r.Context(), body.Container)
		if err != nil {
			writeJSON(w, http.StatusConflict, map[string]any{"outcome": outcome, "error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, outcome)
	}))
}

// authorized guards routes that change something. They always need the bearer
// token: without one configured, anything that can reach the port, including a
// page in the operator's browser, could trigger updates.
func (s *Server) authorized(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.token == "" {
			writeError(w, http.StatusForbidden, "this endpoint is disabled until api.token (DRYDOCK_API_TOKEN) is set")
			return
		}
		if !s.validToken(r) {
			unauthorized(w)
			return
		}
		next(w, r)
	}
}

// readable guards routes that only report state. They are open when the
// operator configured neither a token nor a dashboard password; otherwise they
// need the token or a signed-in dashboard session.
func (s *Server) readable(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		open := s.token == "" && !s.uiAuth
		if !open && !s.validToken(r) && !s.signedIn(r) {
			unauthorized(w)
			return
		}
		next(w, r)
	}
}

func (s *Server) validToken(r *http.Request) bool {
	tok, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || s.token == "" {
		return false
	}
	// Hash first so the comparison does not depend on the length either.
	got, want := sha256.Sum256([]byte(tok)), sha256.Sum256([]byte(s.token))
	return subtle.ConstantTimeCompare(got[:], want[:]) == 1
}

func (s *Server) signedIn(r *http.Request) bool {
	return s.uiAuth && s.ui != nil && s.ui.SignedIn(r)
}

func unauthorized(w http.ResponseWriter) {
	w.Header().Set("WWW-Authenticate", "Bearer")
	writeError(w, http.StatusUnauthorized, "invalid or missing bearer token")
}

// withoutSnapshots drops the recorded container configuration. It includes
// environment variables, which routinely hold credentials.
func withoutSnapshots(entries []state.Entry) []state.Entry {
	out := make([]state.Entry, len(entries))
	for i, e := range entries {
		e.Snapshot = nil
		out[i] = e
	}
	return out
}

func (s *Server) logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(sw, r)
		s.log.Debug("http request", "method", r.Method, "path", r.URL.Path, "status", sw.status, "duration", time.Since(start).Round(time.Millisecond))
	})
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

// Listen binds the API address so a bad address fails at startup rather than
// silently in a goroutine.
func Listen(addr string) (net.Listener, error) {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("listen on %s: %w", addr, err)
	}
	return ln, nil
}

// Serve runs the HTTP server until ctx is cancelled.
func (s *Server) Serve(ctx context.Context, addr string) error {
	ln, err := Listen(addr)
	if err != nil {
		return err
	}
	return s.ServeListener(ctx, ln)
}

// ServeListener serves on an already-bound listener.
func (s *Server) ServeListener(ctx context.Context, ln net.Listener) error {
	srv := &http.Server{
		Handler:           s.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
		WriteTimeout:      15 * time.Minute,
		// Cancel synchronous runs on shutdown; the engine restores whatever
		// they had in flight.
		BaseContext: func(net.Listener) context.Context { return ctx },
	}
	errCh := make(chan error, 1)
	go func() {
		s.log.Info("api listening", "addr", ln.Addr().String())
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()
	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		return srv.Shutdown(shutdownCtx)
	case err := <-errCh:
		return err
	}
}

// decodeOptional decodes a JSON body into v, accepting an empty one. It does
// not rely on Content-Length, which chunked requests do not carry: ignoring
// such a body would turn a dry run into a real one.
func decodeOptional(w http.ResponseWriter, r *http.Request, v any) error {
	err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(v)
	if errors.Is(err, io.EOF) {
		return nil
	}
	return err
}

func queryOnly(r *http.Request) []string {
	var out []string
	for _, v := range r.URL.Query()["container"] {
		if v != "" {
			out = append(out, v)
		}
	}
	return out
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
}

func writeText(w http.ResponseWriter, code int, s string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(code)
	_, _ = w.Write([]byte(s))
}

func writeError(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}
