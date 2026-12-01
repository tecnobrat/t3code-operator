package registry

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/go-containerregistry/pkg/name"
	"github.com/google/go-containerregistry/pkg/registry"
	"github.com/google/go-containerregistry/pkg/v1/random"
	"github.com/google/go-containerregistry/pkg/v1/remote"
)

func testRegistry(t *testing.T) (host string, requests *atomic.Int32) {
	t.Helper()
	requests = &atomic.Int32{}
	handler := registry.New()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	return u.Host, requests
}

func push(t *testing.T, image string) string {
	t.Helper()
	img, err := random.Image(64, 1)
	if err != nil {
		t.Fatal(err)
	}
	ref, err := name.ParseReference(image)
	if err != nil {
		t.Fatal(err)
	}
	if err := remote.Write(ref, img); err != nil {
		t.Fatal(err)
	}
	digest, err := img.Digest()
	if err != nil {
		t.Fatal(err)
	}
	return digest.String()
}

func TestResolvePinsTagToCurrentDigest(t *testing.T) {
	host, _ := testRegistry(t)
	image := host + "/t3/environment:latest"
	digest := push(t, image)

	r := &Resolver{TTL: time.Minute}
	got, err := r.Resolve(context.Background(), image)
	if err != nil {
		t.Fatal(err)
	}
	if got != image+"@"+digest {
		t.Errorf("resolved = %q, want %q", got, image+"@"+digest)
	}
}

func TestResolveCachesUntilTTLThenSeesTheMovedTag(t *testing.T) {
	host, requests := testRegistry(t)
	image := host + "/t3/environment:latest"
	push(t, image)

	r := &Resolver{TTL: time.Hour}
	first, err := r.Resolve(context.Background(), image)
	if err != nil {
		t.Fatal(err)
	}
	moved := push(t, image)
	before := requests.Load()
	if again, _ := r.Resolve(context.Background(), image); again != first || requests.Load() != before {
		t.Errorf("cached resolve = %q after %d registry requests, want %q from cache", again, requests.Load()-before, first)
	}

	r.cache[image] = entry{pinned: first, expires: time.Now()}
	if got, err := r.Resolve(context.Background(), image); err != nil || !strings.HasSuffix(got, "@"+moved) {
		t.Errorf("resolved = %q, %v, want the moved digest %s", got, err, moved)
	}
}

func TestResolveLeavesDigestReferencesAlone(t *testing.T) {
	image := "registry.invalid/t3/environment@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	if got, err := (&Resolver{}).Resolve(context.Background(), image); err != nil || got != image {
		t.Errorf("resolved = %q, %v", got, err)
	}
}

func TestResolveReportsMissingTags(t *testing.T) {
	host, _ := testRegistry(t)
	if _, err := (&Resolver{}).Resolve(context.Background(), host+"/t3/environment:0.0.0"); err == nil {
		t.Fatal("resolved a tag that does not exist")
	}
}

func TestResolveRejectsMalformedImages(t *testing.T) {
	if _, err := (&Resolver{}).Resolve(context.Background(), "Not A Valid//Image"); err == nil {
		t.Fatal("resolved a malformed image")
	}
}

func TestResolveGivesUpOnAStalledRegistry(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-release }))
	t.Cleanup(func() {
		close(release)
		srv.Close()
	})
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}

	done := make(chan error, 1)
	go func() {
		_, err := (&Resolver{Timeout: 50 * time.Millisecond}).Resolve(context.Background(), u.Host+"/t3/environment:latest")
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("resolved against a registry that never answered")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("lookup did not time out")
	}
}
