package core_test

import (
	"testing"

	"github.com/matchalatte2609/flakefleet/internal/core"
)

func TestCacheKey(t *testing.T) {
	env := map[string]string{"A": "1", "B": "2"}
	key := core.CacheKey("hash", "TestX", env)

	if again := core.CacheKey("hash", "TestX", map[string]string{"B": "2", "A": "1"}); again != key {
		t.Errorf("same inputs gave different keys: %s and %s", key, again)
	}

	different := map[string]string{
		"binary hash":    core.CacheKey("other", "TestX", env),
		"test name":      core.CacheKey("hash", "TestY", env),
		"env value":      core.CacheKey("hash", "TestX", map[string]string{"A": "1", "B": "3"}),
		"no env":         core.CacheKey("hash", "TestX", nil),
		"shifted border": core.CacheKey("hashT", "estX", env),
	}
	for name, other := range different {
		if other == key {
			t.Errorf("changing the %s did not change the key", name)
		}
	}
}
