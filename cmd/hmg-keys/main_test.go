package main

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/rscottlundgren/hybrid-model-gateway/internal/keys"
)

func TestIssueListRevoke(t *testing.T) {
	ctx := context.Background()
	store := keys.NewMemStore()
	now := time.Date(2026, 12, 12, 19, 30, 0, 0, time.UTC)

	var out, errOut bytes.Buffer
	if err := run(ctx, store, []string{"issue", "rscott"}, &out, &errOut, now); err != nil {
		t.Fatal(err)
	}
	key := strings.TrimSpace(out.String())
	if !keys.WellFormed(key) || strings.Contains(errOut.String(), key) {
		t.Fatalf("stdout must be the key alone, and stderr must not repeat it: %q / %q", out.String(), errOut.String())
	}
	rec, err := keys.NewChecker(store).Check(ctx, key)
	if err != nil || rec.Owner != "rscott" {
		t.Fatalf("issued key doesn't check: %v %v", rec, err)
	}

	out.Reset()
	_ = run(ctx, store, []string{"list"}, &out, &errOut, now)
	if !strings.Contains(out.String(), rec.ID) || !strings.Contains(out.String(), "active") || strings.Contains(out.String(), key) {
		t.Errorf("list = %q", out.String())
	}

	if err := run(ctx, store, []string{"revoke", rec.ID}, &out, &errOut, now); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	_ = run(ctx, store, []string{"list"}, &out, &errOut, now)
	if !strings.Contains(out.String(), "revoked") {
		t.Errorf("after revoke, list = %q", out.String())
	}
}

func TestUsage(t *testing.T) {
	for _, args := range [][]string{nil, {"issue"}, {"revoke"}, {"frobnicate"}} {
		if err := run(context.Background(), keys.NewMemStore(), args, &bytes.Buffer{}, &bytes.Buffer{}, time.Now()); err == nil {
			t.Errorf("%v: want a usage error", args)
		}
	}
}
