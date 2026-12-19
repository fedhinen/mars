package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func savedBookmark(name string) Bookmark {
	return Bookmark{
		Name: name, Type: SessionTypeRemoteHost, Profile: "dev", Region: "us-east-1",
		InstanceID: "i-001", InstanceName: "bastion", Host: "db.internal", RemotePort: 5432, LocalPort: 15432,
	}
}

func writeConfig(t *testing.T, contents string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func readConfig(t *testing.T, path string) string {
	t.Helper()
	contents, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(contents)
}

func TestAppendBookmarkKeepsExampleUntouched(t *testing.T) {
	t.Parallel()
	original, err := os.ReadFile(filepath.Join("..", "..", "config.example.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	path := writeConfig(t, string(original))
	if err := AppendBookmark(path, savedBookmark("orders-db")); err != nil {
		t.Fatal(err)
	}
	updated := readConfig(t, path)
	if !strings.HasPrefix(updated, string(original)) {
		t.Fatalf("original content was modified:\n%s", updated)
	}
	comments := 0
	for _, line := range strings.Split(string(original), "\n") {
		if !strings.HasPrefix(strings.TrimSpace(line), "#") {
			continue
		}
		comments++
		if !strings.Contains(updated, line) {
			t.Errorf("comment %q lost", line)
		}
	}
	if comments == 0 {
		t.Fatal("config.example.yaml has no comments to check")
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.Bookmarks[len(cfg.Bookmarks)-1]; !reflect.DeepEqual(got, savedBookmark("orders-db")) {
		t.Fatalf("last bookmark = %+v", got)
	}
	if len(cfg.Bookmarks) != 4 {
		t.Fatalf("bookmarks = %d, want 4", len(cfg.Bookmarks))
	}
}

func TestAppendBookmarkInsertsBeforeNextKey(t *testing.T) {
	t.Parallel()
	path := writeConfig(t, `# my bookmarks
bookmarks:
  - name: api # main api
    type: shell
    profile: dev
    region: us-east-1
    instance_id: i-001

# shared targets
targets:
  - name: orders
    host: orders.internal
    remote_port: 5432
`)
	if err := AppendBookmark(path, savedBookmark("orders-db")); err != nil {
		t.Fatal(err)
	}
	updated := readConfig(t, path)
	for _, want := range []string{"# my bookmarks", "# main api", "\n\n# shared targets\ntargets:"} {
		if !strings.Contains(updated, want) {
			t.Errorf("updated config lost %q:\n%s", want, updated)
		}
	}
	if strings.Index(updated, "orders-db") > strings.Index(updated, "# shared targets") {
		t.Fatalf("bookmark was not inserted inside the bookmarks list:\n%s", updated)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Bookmarks) != 2 || len(cfg.Targets) != 1 || cfg.Bookmarks[1].Name != "orders-db" {
		t.Fatalf("loaded = %+v", cfg)
	}
}

func TestAppendBookmarkAddsMissingKey(t *testing.T) {
	t.Parallel()
	path := writeConfig(t, `# only targets here
targets:
  - name: orders
    host: orders.internal
    remote_port: 5432
`)
	if err := AppendBookmark(path, savedBookmark("orders-db")); err != nil {
		t.Fatal(err)
	}
	updated := readConfig(t, path)
	if !strings.Contains(updated, "# only targets here") {
		t.Fatalf("comment lost:\n%s", updated)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Bookmarks) != 1 || len(cfg.Targets) != 1 {
		t.Fatalf("loaded = %+v", cfg)
	}
}

func TestAppendBookmarkEmptyListFallsBackToNodes(t *testing.T) {
	t.Parallel()
	for _, contents := range []string{"# keep me\nbookmarks: []\n", "# keep me\nbookmarks:\n"} {
		path := writeConfig(t, contents)
		if err := AppendBookmark(path, savedBookmark("orders-db")); err != nil {
			t.Fatalf("%q: %v", contents, err)
		}
		updated := readConfig(t, path)
		if !strings.Contains(updated, "# keep me") {
			t.Errorf("%q: comment lost:\n%s", contents, updated)
		}
		cfg, err := Load(path)
		if err != nil {
			t.Fatal(err)
		}
		if len(cfg.Bookmarks) != 1 {
			t.Fatalf("%q: bookmarks = %d, want 1", contents, len(cfg.Bookmarks))
		}
	}
}

func TestAppendBookmarkCreatesFile(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "nested", "config.yaml")
	if err := AppendBookmark(path, savedBookmark("orders-db")); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("permissions = %o, want 600", info.Mode().Perm())
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Bookmarks) != 1 || !reflect.DeepEqual(cfg.Bookmarks[0], savedBookmark("orders-db")) {
		t.Fatalf("bookmarks = %+v", cfg.Bookmarks)
	}
}

func TestAppendBookmarkRejectsDuplicatesAndInvalid(t *testing.T) {
	t.Parallel()
	path := writeConfig(t, "")
	if err := AppendBookmark(path, savedBookmark("orders-db")); err != nil {
		t.Fatal(err)
	}
	before := readConfig(t, path)
	if err := AppendBookmark(path, savedBookmark("orders-db")); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("duplicate error = %v", err)
	}
	invalid := savedBookmark("broken")
	invalid.Host = ""
	if err := AppendBookmark(path, invalid); err == nil {
		t.Fatal("invalid bookmark was accepted")
	}
	if readConfig(t, path) != before {
		t.Fatal("a rejected bookmark modified the file")
	}
}
