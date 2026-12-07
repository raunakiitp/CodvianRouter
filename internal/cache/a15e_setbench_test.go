package cache

import (
	"context"
	"testing"
	"time"
)

// A15 continuation-2: the request path stores every response through the
// persistent  exact cache, whose SetForTenant writes the row to SQLite
// synchronously (M6.2b write-through). This measures that write, which is
// what an async rebuild has to beat.
func BenchmarkPersistentCacheSetForTenant(b *testing.B) {
	p, err := OpenPersistentCache(b.TempDir()+"/cache.db", 1000)
	if err != nil {
		b.Fatalf("open: %v", err)
	}
	b.Cleanup(func() { p.Close() })
	ctx := context.Background()
	resp := CachedResponse{Content: "a cached answer", Model: "m"}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := p.SetForTenant(ctx, keyFor(i), "tenant", resp, time.Hour); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkPersistentCacheGet(b *testing.B) {
	p, err := OpenPersistentCache(b.TempDir()+"/cache.db", 1000)
	if err != nil {
		b.Fatalf("open: %v", err)
	}
	b.Cleanup(func() { p.Close() })
	ctx := context.Background()
	if err := p.SetForTenant(ctx, "k", "t", CachedResponse{Content: "x"}, time.Hour); err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, ok := p.Get(ctx, "k"); !ok {
			b.Fatal("miss")
		}
	}
}

func keyFor(i int) string { return "key-" + string(rune('a'+i%26)) + string(rune('a'+(i/26)%26)) + "x" }
