package git

import (
	"context"
	"sync"
)

type remoteRefSnapshotKey struct{}

// Each ls-remote is a network round trip; planning reuses one listing per destination.
type remoteRefSnapshot struct {
	mu       sync.Mutex
	listings map[string]*remoteRefListing
}

type remoteRefListing struct {
	once sync.Once
	out  string
	err  error
}

// WithRemoteRefSnapshot makes RemoteRefSHA and RemoteRefSHAAt under ctx answer
// from a single listing per destination taken on first use. Use it only for
// read-only planning; mutations must read the remote live. An existing
// snapshot in ctx is kept so nested planning shares it.
func WithRemoteRefSnapshot(ctx context.Context) context.Context {
	if _, ok := ctx.Value(remoteRefSnapshotKey{}).(*remoteRefSnapshot); ok {
		return ctx
	}
	return context.WithValue(ctx, remoteRefSnapshotKey{}, &remoteRefSnapshot{listings: make(map[string]*remoteRefListing)})
}

func readRemoteRef(ctx context.Context, key, ref string, run func(flags []string, patterns ...string) (string, error)) (string, error) {
	snap, _ := ctx.Value(remoteRefSnapshotKey{}).(*remoteRefSnapshot)
	if snap == nil {
		out, err := run(nil, ref)
		if err != nil {
			return "", err
		}
		return parseRemoteRefSHA(out, ref)
	}
	snap.mu.Lock()
	listing := snap.listings[key]
	if listing == nil {
		listing = &remoteRefListing{}
		snap.listings[key] = listing
	}
	snap.mu.Unlock()
	listing.once.Do(func() { listing.out, listing.err = run([]string{"--heads", "--tags"}) })
	if listing.err != nil {
		return "", listing.err
	}
	sha, _, err := findRemoteRef(listing.out, ref)
	return sha, err
}
