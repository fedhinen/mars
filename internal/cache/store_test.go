package cache

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestStoreLoadHonorsTTL(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	store := Store{Dir: dir, TTL: time.Minute}
	want := []string{"i-1", "i-2"}
	if err := store.Save("instances-us-east-1", want); err != nil {
		t.Fatal(err)
	}

	var got []string
	hit, err := store.Load("instances-us-east-1", &got)
	if err != nil || !hit || len(got) != len(want) {
		t.Fatalf("fresh Load() = %#v, %v, %v", got, hit, err)
	}

	path := filepath.Join(dir, "instances-us-east-1.json")
	old := time.Now().Add(-2 * time.Minute)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	hit, err = store.Load("instances-us-east-1", &got)
	if err != nil || hit {
		t.Fatalf("expired Load() hit = %v, err = %v", hit, err)
	}
}

func TestKeyEscapesUnsafeProfiles(t *testing.T) {
	t.Parallel()
	for _, profile := range []string{"../evil/x", "a/b", `a\b`, "..", "prod.with.dots"} {
		key := Key("instances", profile, "us-east-1")
		for _, unsafe := range []string{"/", `\`, ".."} {
			if strings.Contains(key, unsafe) {
				t.Fatalf("Key(%q) = %q contains %q", profile, key, unsafe)
			}
		}
	}
	if Key("instances", "prod", "us-east-1") == Key("instances", "dev", "us-east-1") {
		t.Fatal("different profiles produced the same key")
	}
	if got := Key("instances", "prod", "us-east-1"); got != "instances-prod-us-east-1" {
		t.Fatalf("Key() = %q, want readable instances-prod-us-east-1", got)
	}

	dir := t.TempDir()
	store := Store{Dir: dir, TTL: time.Minute}
	key := Key("instances", "../evil/x", "us-east-1")
	if err := store.Save(key, []string{"i-1"}); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 || entries[0].Name() != key+".json" {
		t.Fatalf("cache dir entries = %v, err = %v; want only %s.json", entries, err, key)
	}
	var got []string
	if hit, err := store.Load(key, &got); !hit || err != nil || len(got) != 1 {
		t.Fatalf("Load() = %v, %v, %v", got, hit, err)
	}
}
