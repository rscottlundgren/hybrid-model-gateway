package keys

import (
	"context"
	"errors"
	"sync"
)

// MemStore is a Store in memory, for tests and local runs.
type MemStore struct {
	mu   sync.Mutex
	recs map[string]Record
	// Gets counts Get calls (tests use it to check caching).
	Gets int
	// Fail, if set, is returned by Get.
	Fail error
}

func NewMemStore() *MemStore { return &MemStore{recs: map[string]Record{}} }

func (m *MemStore) Get(_ context.Context, h string) (*Record, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.Gets++
	if m.Fail != nil {
		return nil, m.Fail
	}
	r, ok := m.recs[h]
	if !ok {
		return nil, ErrNotFound
	}
	return &r, nil
}

func (m *MemStore) Put(_ context.Context, r *Record) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.recs[r.Hash] = *r
	return nil
}

func (m *MemStore) List(context.Context) ([]Record, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Record, 0, len(m.recs))
	for _, r := range m.recs {
		out = append(out, r)
	}
	return out, nil
}

func (m *MemStore) Revoke(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for h, r := range m.recs {
		if r.ID == id {
			r.Disabled = true
			m.recs[h] = r
			return nil
		}
	}
	return errors.New("no key with ID " + id)
}
