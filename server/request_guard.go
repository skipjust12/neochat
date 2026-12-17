package server

import (
	"context"
	"errors"
	"log"
	"neochat/auth"
	"neochat/idempotency"
	"net/http"
	"time"
)

// Less than idempotency's 15-minute lease, leaving time for bounded cleanup.
const requestTimeout = 12 * time.Minute

func (s *Server) chatTimeout() time.Duration {
	if s.RequestTimeout > 0 {
		return s.RequestTimeout
	}
	return requestTimeout
}

// acquireRequest permits one active chat per user across server instances.
// Client idempotency keys use a different namespace in the same store.
func (s *Server) acquireRequest(ctx context.Context, req chatRequest, cancelWork context.CancelFunc) (func(), error) {
	if s.Idempotency == nil {
		return func() {}, nil
	}
	lease, _, err := s.Idempotency.Reserve(ctx, req.UserID, "active-request")
	if err != nil {
		return nil, err
	}
	stop := make(chan struct{})
	if store, ok := s.Idempotency.(interface {
		RenewActive(context.Context, string, string) error
	}); ok {
		go func() {
			ticker := time.NewTicker(idempotency.ActiveTTL / 3)
			defer ticker.Stop()
			for {
				select {
				case <-stop:
					return
				case <-ticker.C:
					refresh, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
					err := store.RenewActive(refresh, req.UserID, lease.Owner)
					cancel()
					if err != nil {
						select {
						case <-stop:
							return
						default:
						}
						log.Printf("active request renewal failed: %v", err)
						cancelWork()
						return
					}
				}
			}
		}()
	}
	return func() {
		close(stop)
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		for attempt := 0; attempt < 2; attempt++ {
			err := s.Idempotency.Release(cleanup, req.UserID, "active-request", lease.Owner)
			if err == nil || errors.Is(err, idempotency.ErrLeaseLost) {
				return
			}
			log.Printf("active request release failed: %v", err)
		}
	}, nil
}

func (s *Server) withRequestSlot(next identityHandler) identityHandler {
	return func(w http.ResponseWriter, r *http.Request, identity auth.Identity) {
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()
		release, err := s.acquireRequest(ctx, chatRequest{UserID: identity.UserID}, cancel)
		if err != nil {
			status := http.StatusServiceUnavailable
			if errors.Is(err, idempotency.ErrInFlight) {
				status = http.StatusTooManyRequests
			}
			http.Error(w, "request temporarily unavailable", status)
			return
		}
		defer release()
		next(w, r.WithContext(ctx), identity)
	}
}

// withReadTimeout bounds a read endpoint. Reads don't take the
// active-request slot: another device must be able to open a chat while
// a reply streams into it (live.go). They stay bounded and rate limited.
func (s *Server) withReadTimeout(next identityHandler) identityHandler {
	return func(w http.ResponseWriter, r *http.Request, identity auth.Identity) {
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()
		next(w, r.WithContext(ctx), identity)
	}
}
