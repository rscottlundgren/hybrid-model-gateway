// Command hmg-keys issues, lists and revokes the gateway's API keys
// (ADR-0003).
//
//	hmg-keys issue OWNER   print a new key, once, and store its hash
//	hmg-keys list          IDs, owners, dates and status; never keys
//	hmg-keys revoke ID     disable a key (takes effect within a minute)
//
// The table is HMG_KEYS_TABLE (default hybrid-model-gateway-api-keys);
// AWS credentials come from the usual places (AWS_PROFILE, AWS_REGION).
//
// issue writes the key alone to standard output and everything else to
// standard error, so the key can go straight into a password manager
// without appearing on screen:
//
//	hmg-keys issue rscott | op item create --category "API Credential" ... credential[password]=-
package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"sort"
	"text/tabwriter"
	"time"

	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"

	"github.com/rscottlundgren/hybrid-model-gateway/internal/keys"
)

func main() {
	table := os.Getenv("HMG_KEYS_TABLE")
	if table == "" {
		table = "hybrid-model-gateway-api-keys"
	}
	ctx := context.Background()
	cfg, err := awsconfig.LoadDefaultConfig(ctx)
	if err != nil {
		fail(err)
	}
	store := &keys.Dynamo{Client: dynamodb.NewFromConfig(cfg), Table: table}
	if err := run(ctx, store, os.Args[1:], os.Stdout, os.Stderr, time.Now()); err != nil {
		fail(err)
	}
}

func run(ctx context.Context, store keys.Store, args []string, stdout, stderr io.Writer, now time.Time) error {
	if len(args) == 0 {
		return usage()
	}
	switch args[0] {
	case "issue":
		if len(args) != 2 || args[1] == "" {
			return usage()
		}
		key, rec := keys.New(args[1], now)
		if err := store.Put(ctx, rec); err != nil {
			return err
		}
		fmt.Fprintf(stderr, "issued %s for %s; the key is printed once, on standard output\n", rec.ID, rec.Owner)
		fmt.Fprintln(stdout, key)
	case "list":
		recs, err := store.List(ctx)
		if err != nil {
			return err
		}
		sort.Slice(recs, func(i, j int) bool { return recs[i].CreatedAt.Before(recs[j].CreatedAt) })
		w := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(w, "ID\tOWNER\tCREATED\tSTATUS")
		for _, r := range recs {
			status := "active"
			if r.Disabled {
				status = "revoked"
			}
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", r.ID, r.Owner, r.CreatedAt.Format("2006-01-02 15:04"), status)
		}
		return w.Flush()
	case "revoke":
		if len(args) != 2 {
			return usage()
		}
		if err := store.Revoke(ctx, args[1]); err != nil {
			return err
		}
		fmt.Fprintf(stderr, "revoked %s; gateways stop accepting it within a minute\n", args[1])
	default:
		return usage()
	}
	return nil
}

func usage() error {
	return fmt.Errorf("usage: hmg-keys issue OWNER | list | revoke ID")
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "hmg-keys:", err)
	os.Exit(1)
}
