package httpapi

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5/middleware"
)

func (s *Server) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Request-Id", middleware.GetReqID(r.Context()))
		next.ServeHTTP(w, r)
	})
}

func (s *Server) cors(next http.Handler) http.Handler {
	allowed := map[string]bool{}
	for _, origin := range s.cfg.CORSOrigins {
		allowed[origin] = true
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		w.Header().Add("Vary", "Origin")
		if allowed[origin] {
			w.Header().Set("Access-Control-Allow-Origin", origin)
		}
		w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type, X-Idempotency-Key, X-Client-Platform, X-Step-Up-Verified")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PATCH, OPTIONS")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

type rateWindow struct {
	start time.Time
	count int
}

var requestRates = struct {
	sync.Mutex
	items map[string]*rateWindow
}{items: map[string]*rateWindow{}}

func (s *Server) rateLimit(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/health" || r.URL.Path == "/ready" || r.URL.Path == "/metrics" {
			next.ServeHTTP(w, r)
			return
		}
		key := r.RemoteAddr
		limit := 240
		if strings.Contains(r.URL.Path, "webhook") {
			limit = 600
		}
		now := time.Now()
		requestRates.Lock()
		window := requestRates.items[key]
		if window == nil || now.Sub(window.start) >= time.Minute {
			window = &rateWindow{start: now}
			requestRates.items[key] = window
		}
		window.count++
		count := window.count
		if len(requestRates.items) > 10_000 {
			for candidate, item := range requestRates.items {
				if now.Sub(item.start) > 2*time.Minute {
					delete(requestRates.items, candidate)
				}
			}
		}
		requestRates.Unlock()
		if count > limit {
			w.Header().Set("Retry-After", "60")
			writeError(w, http.StatusTooManyRequests, "rate_limited", "Too many requests; retry after the rate-limit window")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) requireRole(role string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !currentUser(r).HasRole(role) {
				writeError(w, http.StatusForbidden, "forbidden", "This operation requires an authorized staff role")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

func (s *Server) requireStepUp(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user := currentUser(r)
		sandboxVerified := s.cfg.Environment == "sandbox" && r.Header.Get("X-Step-Up-Verified") == "true"
		if !user.StepUp && !sandboxVerified {
			writeError(w, http.StatusForbidden, "step_up_required", "Recent multi-factor authentication is required for this operation")
			return
		}
		next.ServeHTTP(w, r)
	})
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(status int) {
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}

func (w *statusWriter) Write(value []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(value)
}

func (s *Server) auditMutations(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet || r.Method == http.MethodOptions {
			next.ServeHTTP(w, r)
			return
		}
		user := currentUser(r)
		writer := &statusWriter{ResponseWriter: w}
		next.ServeHTTP(writer, r)
		status := writer.status
		if status == 0 {
			status = http.StatusOK
		}
		stepUp := user.StepUp || (s.cfg.Environment == "sandbox" && r.Header.Get("X-Step-Up-Verified") == "true")
		_, _ = s.pool.Exec(context.Background(), `INSERT INTO audit_log(actor_id, actor_subject, action,
			resource_type, resource_id, request_id, step_up, ip_address, detail)
			VALUES($1,$2,$3,'http_request',$4,$5,$6,NULLIF($7,'')::inet,$8)`, user.ID, user.ID,
			r.Method+" "+r.URL.Path, r.URL.Path, middleware.GetReqID(r.Context()), stepUp,
			strings.Split(r.RemoteAddr, ":")[0], map[string]any{"status": status})
	})
}
