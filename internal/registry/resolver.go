// Package registry resolves image tags to the digests they currently point to.
package registry

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/google/go-containerregistry/pkg/authn"
	"github.com/google/go-containerregistry/pkg/name"
	"github.com/google/go-containerregistry/pkg/v1/remote"
)

// Resolver pins an image to its current digest, caching each answer for TTL so every environment on a channel
// shares one registry request.
type Resolver struct {
	TTL     time.Duration
	Options []remote.Option

	mu    sync.Mutex
	cache map[string]entry
}

type entry struct {
	pinned  string
	expires time.Time
}

// Resolve returns image with the digest its tag points to appended, as in repo:tag@sha256:...; an image that
// already names a digest is returned unchanged.
func (r *Resolver) Resolve(ctx context.Context, image string) (string, error) {
	ref, err := name.ParseReference(image)
	if err != nil {
		return "", err
	}
	if _, ok := ref.(name.Digest); ok {
		return image, nil
	}

	r.mu.Lock()
	cached, ok := r.cache[image]
	r.mu.Unlock()
	if ok && time.Now().Before(cached.expires) {
		return cached.pinned, nil
	}

	opts := append([]remote.Option{remote.WithContext(ctx), remote.WithAuthFromKeychain(authn.DefaultKeychain)}, r.Options...)
	desc, err := remote.Head(ref, opts...)
	if err != nil {
		return "", fmt.Errorf("resolve %s: %w", image, err)
	}
	pinned := image + "@" + desc.Digest.String()

	r.mu.Lock()
	if r.cache == nil {
		r.cache = map[string]entry{}
	}
	r.cache[image] = entry{pinned: pinned, expires: time.Now().Add(r.TTL)}
	r.mu.Unlock()
	return pinned, nil
}
