package auth

import (
	"context"
	"crypto/sha256"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"cougarchat/internal/store"
)

const (
	CookieName = "cougarchat_session"
	// SessionTTL is a sliding window: any use within it extends the session,
	// so family phones stay signed in.
	SessionTTL = 90 * 24 * time.Hour
	touchEvery = time.Hour
)

type Sessions struct {
	Store        *store.Store
	CookieSecure string // auto | true | false
}

func hashToken(tok string) []byte {
	h := sha256.Sum256([]byte(tok))
	return h[:]
}

func (s *Sessions) secure(r *http.Request) bool {
	switch s.CookieSecure {
	case "true":
		return true
	case "false":
		return false
	}
	return r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

// Start creates a session and sets the cookie.
func (s *Sessions) Start(w http.ResponseWriter, r *http.Request, userID int64) error {
	tok := RandomToken(32)
	exp := time.Now().Add(SessionTTL)
	ua := r.UserAgent()
	if len(ua) > 200 {
		ua = ua[:200]
	}
	if err := s.Store.CreateSession(r.Context(), hashToken(tok), userID, exp.UnixMilli(), ua); err != nil {
		return err
	}
	s.setCookie(w, r, tok, exp)
	return nil
}

func (s *Sessions) setCookie(w http.ResponseWriter, r *http.Request, tok string, exp time.Time) {
	http.SetCookie(w, &http.Cookie{
		Name:     CookieName,
		Value:    tok,
		Path:     "/",
		Expires:  exp,
		MaxAge:   int(time.Until(exp).Seconds()),
		HttpOnly: true,
		Secure:   s.secure(r),
		SameSite: http.SameSiteLaxMode,
	})
}

func (s *Sessions) End(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(CookieName); err == nil {
		_ = s.Store.DeleteSession(r.Context(), hashToken(c.Value))
	}
	http.SetCookie(w, &http.Cookie{Name: CookieName, Value: "", Path: "/", MaxAge: -1, HttpOnly: true,
		Secure: s.secure(r), SameSite: http.SameSiteLaxMode})
}

// CurrentTokenHash returns the hash of the request's session token, if any.
func CurrentTokenHash(r *http.Request) []byte {
	c, err := r.Cookie(CookieName)
	if err != nil {
		return nil
	}
	return hashToken(c.Value)
}

var ErrNoSession = errors.New("not signed in")

// Resolve returns the signed-in user, sliding the expiry forward at most hourly.
func (s *Sessions) Resolve(w http.ResponseWriter, r *http.Request) (*store.User, error) {
	c, err := r.Cookie(CookieName)
	if err != nil || c.Value == "" {
		return nil, ErrNoSession
	}
	th := hashToken(c.Value)
	ctx := r.Context()
	sess, err := s.Store.GetSession(ctx, th)
	if err != nil {
		return nil, ErrNoSession
	}
	nowMs := time.Now().UnixMilli()
	if sess.ExpiresAt < nowMs {
		_ = s.Store.DeleteSession(ctx, th)
		return nil, ErrNoSession
	}
	u, err := s.Store.GetUser(ctx, sess.UserID)
	if err != nil || u.Disabled {
		return nil, ErrNoSession
	}
	if nowMs-sess.LastSeen > touchEvery.Milliseconds() {
		exp := time.Now().Add(SessionTTL)
		if err := s.Store.TouchSession(ctx, th, exp.UnixMilli()); err == nil {
			s.setCookie(w, r, c.Value, exp)
		}
	}
	return u, nil
}

type ctxKey struct{}

func WithUser(ctx context.Context, u *store.User) context.Context {
	return context.WithValue(ctx, ctxKey{}, u)
}

func UserFrom(ctx context.Context) *store.User {
	u, _ := ctx.Value(ctxKey{}).(*store.User)
	return u
}

// Limiter throttles failed logins per username and per client address.
type Limiter struct {
	mu      sync.Mutex
	fails   map[string][]time.Time
	Max     int
	Window  time.Duration
	nowFunc func() time.Time
}

func NewLimiter(max int, window time.Duration) *Limiter {
	return &Limiter{fails: map[string][]time.Time{}, Max: max, Window: window, nowFunc: time.Now}
}

func (l *Limiter) prune(key string, now time.Time) []time.Time {
	ts := l.fails[key]
	i := 0
	for i < len(ts) && now.Sub(ts[i]) > l.Window {
		i++
	}
	ts = ts[i:]
	if len(ts) == 0 {
		delete(l.fails, key)
	} else {
		l.fails[key] = ts
	}
	return ts
}

// Allowed reports whether another attempt is permitted for all keys.
func (l *Limiter) Allowed(keys ...string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.nowFunc()
	for _, k := range keys {
		if len(l.prune(k, now)) >= l.Max {
			return false
		}
	}
	return true
}

func (l *Limiter) Fail(keys ...string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.nowFunc()
	for _, k := range keys {
		l.fails[k] = append(l.prune(k, now), now)
	}
}

func (l *Limiter) Reset(keys ...string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, k := range keys {
		delete(l.fails, k)
	}
}
