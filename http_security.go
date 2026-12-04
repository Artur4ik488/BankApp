package main

import (
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

func secureSessionCookie(r *http.Request) bool {
	return r.TLS != nil || os.Getenv("BANKAPP_SECURE_COOKIES") == "true"
}

type authWindow struct {
	count int
	until time.Time
}

type authRateLimit struct {
	mu        sync.Mutex
	windows   map[string]authWindow
	nextSweep time.Time
	slots     chan struct{}
}

func newAuthRateLimit() *authRateLimit {
	return &authRateLimit{windows: make(map[string]authWindow), slots: make(chan struct{}, 4)}
}

func (limit *authRateLimit) allow(ip string, now time.Time) bool {
	limit.mu.Lock()
	defer limit.mu.Unlock()
	if !now.Before(limit.nextSweep) {
		for key, window := range limit.windows {
			if !now.Before(window.until) {
				delete(limit.windows, key)
			}
		}
		limit.nextSweep = now.Add(time.Minute)
	}
	window, exists := limit.windows[ip]
	if !exists && len(limit.windows) >= 2048 {
		return false
	}
	if !now.Before(window.until) {
		window = authWindow{until: now.Add(time.Minute)}
	}
	if window.count >= 12 {
		return false
	}
	window.count++
	limit.windows[ip] = window
	return true
}

func (limit *authRateLimit) wrap(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ip, _, err := net.SplitHostPort(r.RemoteAddr)
		if err != nil {
			ip = r.RemoteAddr
		}
		select {
		case limit.slots <- struct{}{}:
			defer func() { <-limit.slots }()
		default:
			w.Header().Set("Retry-After", "1")
			writeAPIError(w, http.StatusTooManyRequests, "auth_busy", "Sign-in is busy. Try again shortly.")
			return
		}
		if !limit.allow(ip, time.Now()) {
			w.Header().Set("Retry-After", "60")
			writeAPIError(w, http.StatusTooManyRequests, "auth_rate_limited", "Too many sign-in or registration requests. Try again in a minute.")
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		next(w, r)
	}
}

type operationalError struct {
	Route     string    `json:"route"`
	Status    int       `json:"status"`
	CreatedAt time.Time `json:"created_at"`
}

type operationalLog struct {
	mu     sync.Mutex
	events []operationalError
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(status int) {
	if w.status == 0 && status >= 200 {
		w.status = status
	}
	w.ResponseWriter.WriteHeader(status)
}

func (log *operationalLog) wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/api/") {
			next.ServeHTTP(w, r)
			return
		}
		tracked := &statusWriter{ResponseWriter: w}
		next.ServeHTTP(tracked, r)
		if tracked.status >= 500 {
			log.mu.Lock()
			defer log.mu.Unlock()
			if len(log.events) == adminAuditLimit {
				copy(log.events, log.events[1:])
				log.events = log.events[:adminAuditLimit-1]
			}
			log.events = append(log.events, operationalError{Route: r.Pattern, Status: tracked.status, CreatedAt: time.Now().UTC()})
		}
	})
}

func (log *operationalLog) recent() []operationalError {
	log.mu.Lock()
	defer log.mu.Unlock()
	result := make([]operationalError, len(log.events))
	for i := range result {
		result[i] = log.events[len(log.events)-i-1]
	}
	return result
}
