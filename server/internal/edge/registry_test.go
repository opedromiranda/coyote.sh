package edge

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	"coyote.sh/server/internal/account"
)

func TestRegistryAddGetRemove(t *testing.T) {
	r := NewRegistry()
	a := &Tunnel{Subdomain: "swift-otter-1a2b", AccountID: 1}

	if err := r.Add(a, 2); err != nil {
		t.Fatal(err)
	}
	if got := r.Get("swift-otter-1a2b"); got != a {
		t.Errorf("Get = %v, want the added tunnel", got)
	}
	if got := r.Get("unknown"); got != nil {
		t.Errorf("Get(unknown) = %v, want nil", got)
	}

	b := &Tunnel{Subdomain: "swift-otter-1a2b", AccountID: 2}
	if err := r.Add(b, 2); !errors.Is(err, ErrInUse) {
		t.Errorf("same name: want ErrInUse, got %v", err)
	}

	r.Remove(a)
	if r.Get("swift-otter-1a2b") != nil || r.Count(1) != 0 {
		t.Error("tunnel still registered after Remove")
	}
	r.Remove(a) // twice is harmless
	if r.Count(1) != 0 {
		t.Errorf("Count after double Remove = %d", r.Count(1))
	}
}

func TestRegistryLimitPerAccount(t *testing.T) {
	r := NewRegistry()
	first := &Tunnel{Subdomain: "one", AccountID: 1}
	for _, tun := range []*Tunnel{first, {Subdomain: "two", AccountID: 1}} {
		if err := r.Add(tun, 2); err != nil {
			t.Fatal(err)
		}
	}
	if err := r.Add(&Tunnel{Subdomain: "three", AccountID: 1}, 2); !errors.Is(err, ErrTooMany) {
		t.Errorf("third tunnel: want ErrTooMany, got %v", err)
	}
	if err := r.Add(&Tunnel{Subdomain: "three", AccountID: 2}, 2); err != nil {
		t.Errorf("another account is unaffected: %v", err)
	}

	r.Remove(first)
	if err := r.Add(&Tunnel{Subdomain: "four", AccountID: 1}, 2); err != nil {
		t.Errorf("room after Remove: %v", err)
	}
	if r.Count(1) != 2 {
		t.Errorf("Count = %d, want 2", r.Count(1))
	}
}

func TestRegistryStaleRemove(t *testing.T) {
	r := NewRegistry()
	old := &Tunnel{Subdomain: "myapp", AccountID: 1}
	if err := r.Add(old, 5); err != nil {
		t.Fatal(err)
	}
	r.Remove(old)

	// The app reconnects and takes the name again before the old
	// connection's cleanup runs a second time.
	fresh := &Tunnel{Subdomain: "myapp", AccountID: 1}
	if err := r.Add(fresh, 5); err != nil {
		t.Fatal(err)
	}
	r.Remove(old)
	if r.Get("myapp") != fresh || r.Count(1) != 1 {
		t.Error("stale Remove took down the newer tunnel")
	}
}

func TestRegistryConcurrentLimit(t *testing.T) {
	r := NewRegistry()
	const tries, max = 50, 5
	var (
		wg sync.WaitGroup
		mu sync.Mutex
		ok int
	)
	for i := range tries {
		wg.Go(func() {
			if r.Add(&Tunnel{Subdomain: fmt.Sprintf("t%d", i), AccountID: 1}, max) == nil {
				mu.Lock()
				ok++
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	if ok != max || r.Count(1) != max {
		t.Errorf("%d tunnels added (Count %d), want exactly %d", ok, r.Count(1), max)
	}
}

func TestRandomName(t *testing.T) {
	seen := map[string]bool{}
	for range 1000 {
		name := RandomName()
		if got, err := account.ValidSubdomain(name); err != nil || got != name {
			t.Fatalf("RandomName() = %q, not a valid subdomain: %v", name, err)
		}
		seen[name] = true
	}
	if len(seen) < 990 {
		t.Errorf("only %d distinct names in 1000", len(seen))
	}
}
