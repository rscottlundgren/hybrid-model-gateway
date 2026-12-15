package keys

import (
	"context"
	"errors"
	"sync"
	"time"
)

// Checker answers "may this key call the gateway?" with a short cache in
// front of the store, so a busy client costs one table read a minute, not
// one per request. The price: a revoked key keeps working for up to TTL.
type Checker struct {
	Store Store
	// TTL is how long an answer is cached; NegativeTTL is for unknown keys,
	// kept shorter so a newly issued key works quickly.
	TTL, NegativeTTL time.Duration
	Now              func() time.Time

	mu    sync.Mutex
	cache map[string]cached
}

type cached struct {
	rec     *Record // nil: unknown key
	expires time.Time
}

// Why a key was refused.
var (
	ErrMalformed = errors.New("not an hmg_ API key")
	ErrUnknown   = errors.New("unknown API key")
	ErrRevoked   = errors.New("API key revoked")
)

// NewChecker returns a checker with a one-minute cache.
func NewChecker(s Store) *Checker {
	return &Checker{Store: s, TTL: time.Minute, NegativeTTL: 10 * time.Second, Now: time.Now}
}

// Check returns the key's record if it may be used, or why not. A store
// failure is returned as is (the caller answers 503, not 401).
func (c *Checker) Check(ctx context.Context, key string) (*Record, error) {
	if !WellFormed(key) {
		return nil, ErrMalformed
	}
	h := Hash(key)
	now := c.Now()

	c.mu.Lock()
	e, hit := c.cache[h]
	c.mu.Unlock()

	if !hit || now.After(e.expires) {
		rec, err := c.Store.Get(ctx, h)
		switch {
		case errors.Is(err, ErrNotFound):
			e = cached{expires: now.Add(c.NegativeTTL)}
		case err != nil:
			return nil, err
		default:
			e = cached{rec: rec, expires: now.Add(c.TTL)}
		}
		c.mu.Lock()
		if c.cache == nil {
			c.cache = map[string]cached{}
		}
		c.cache[h] = e
		c.mu.Unlock()
	}

	switch {
	case e.rec == nil || !Matches(key, e.rec):
		return nil, ErrUnknown
	case e.rec.Disabled:
		return nil, ErrRevoked
	}
	return e.rec, nil
}
