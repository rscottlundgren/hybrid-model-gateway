package keys

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// memStore is a Store in memory.
type memStore struct {
	recs  map[string]*Record
	gets  int
	fails error
}

func (m *memStore) Get(_ context.Context, h string) (*Record, error) {
	m.gets++
	if m.fails != nil {
		return nil, m.fails
	}
	if r, ok := m.recs[h]; ok {
		c := *r
		return &c, nil
	}
	return nil, ErrNotFound
}
func (m *memStore) Put(_ context.Context, r *Record) error { m.recs[r.Hash] = r; return nil }
func (m *memStore) List(context.Context) ([]Record, error) { return nil, nil }
func (m *memStore) Revoke(_ context.Context, id string) error {
	for _, r := range m.recs {
		if r.ID == id {
			r.Disabled = true
		}
	}
	return nil
}

func TestNewKey(t *testing.T) {
	key, r := New("rscott", time.Unix(0, 0))
	if !strings.HasPrefix(key, "hmg_") || len(key) != 47 || !WellFormed(key) {
		t.Errorf("key %q is not an hmg_ key of 47 characters", key)
	}
	if r.Hash != Hash(key) || strings.Contains(r.Hash, key) || !strings.HasPrefix(r.ID, "key_") || len(r.ID) != 16 {
		t.Errorf("record = %+v", r)
	}
	if other, _ := New("rscott", time.Unix(0, 0)); other == key {
		t.Error("two keys were the same")
	}
}

func TestWellFormed(t *testing.T) {
	for _, s := range []string{"", "hmg_", "sk-abc", "hmg_short", "hmg_" + strings.Repeat("!", 43), "Bearer hmg_x"} {
		if WellFormed(s) {
			t.Errorf("WellFormed(%q) = true", s)
		}
	}
}

func TestCheck(t *testing.T) {
	store := &memStore{recs: map[string]*Record{}}
	good, r := New("rscott", time.Now())
	_ = store.Put(t.Context(), r)
	revoked, r2 := New("old laptop", time.Now())
	r2.Disabled = true
	_ = store.Put(t.Context(), r2)
	unknown, _ := New("nobody", time.Now())
	c := NewChecker(store)

	if rec, err := c.Check(t.Context(), good); err != nil || rec.Owner != "rscott" {
		t.Errorf("good key: %v, %v", rec, err)
	}
	for key, want := range map[string]error{revoked: ErrRevoked, unknown: ErrUnknown, "sk-not-ours": ErrMalformed} {
		if _, err := c.Check(t.Context(), key); !errors.Is(err, want) {
			t.Errorf("Check = %v, want %v", err, want)
		}
	}
}

func TestCheckCaches(t *testing.T) {
	store := &memStore{recs: map[string]*Record{}}
	key, r := New("rscott", time.Now())
	_ = store.Put(t.Context(), r)
	now := time.Unix(1000, 0)
	c := NewChecker(store)
	c.Now = func() time.Time { return now }

	for range 5 {
		if _, err := c.Check(t.Context(), key); err != nil {
			t.Fatal(err)
		}
	}
	if store.gets != 1 {
		t.Errorf("%d store reads for 5 checks, want 1", store.gets)
	}

	// Revoked in the store: still allowed until the cache entry expires.
	_ = store.Revoke(t.Context(), r.ID)
	if _, err := c.Check(t.Context(), key); err != nil {
		t.Errorf("within the TTL the cached answer stands, got %v", err)
	}
	now = now.Add(61 * time.Second)
	if _, err := c.Check(t.Context(), key); !errors.Is(err, ErrRevoked) {
		t.Errorf("after the TTL, want ErrRevoked, got %v", err)
	}
}

func TestCheckStoreFailureIsNotAnAuthFailure(t *testing.T) {
	boom := errors.New("ProvisionedThroughputExceeded")
	c := NewChecker(&memStore{recs: map[string]*Record{}, fails: boom})
	key, _ := New("x", time.Now())
	if _, err := c.Check(t.Context(), key); !errors.Is(err, boom) {
		t.Errorf("err = %v, want the store's error", err)
	}
}
