package fetch

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// flakyGit makes the first `failures` fetches fail before handing over to the real git.
func flakyGit(t *testing.T, failures string) (counter string) {
	t.Helper()
	real, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	counter = filepath.Join(dir, "count")
	script := `#!/bin/bash
if [[ "$3" == fetch ]]; then
  echo x >> "` + counter + `"
  (( $(wc -l < "` + counter + `") > ` + failures + ` )) || { echo "HTTP 503" >&2; exit 128; }
fi
exec "` + real + `" "$@"
`
	if err := os.WriteFile(filepath.Join(dir, "git"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	return counter
}

func remote(t *testing.T) (server, sha string) {
	t.Helper()
	server = t.TempDir()
	repo := filepath.Join(server, "o", "r")
	if err := os.MkdirAll(repo, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init", "-q"}, {"-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false", "commit", "-q", "--allow-empty", "-m", "x"}} {
		if _, err := git(t.Context(), repo, args...); err != nil {
			t.Fatal(err)
		}
	}
	sha, err := git(t.Context(), repo, "rev-parse", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	return "file://" + server, sha
}

func TestFetchRecovers(t *testing.T) {
	server, sha := remote(t)
	flakyGit(t, "2")
	if err := (Fetcher{server, 3, time.Millisecond}).Fetch(t.Context(), "o/r", sha, t.TempDir()); err != nil {
		t.Fatal(err)
	}
}

func TestFetchGivesUp(t *testing.T) {
	server, sha := remote(t)
	counter := flakyGit(t, "99")
	err := (Fetcher{server, 3, time.Millisecond}).Fetch(t.Context(), "o/r", sha, t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "after 3 attempts") || !strings.Contains(err.Error(), "HTTP 503") {
		t.Fatalf("got %v", err)
	}
	if raw, _ := os.ReadFile(counter); len(raw) != len("x\n")*3 {
		t.Errorf("attempts = %q", raw)
	}
}

func TestFetchRejectsAnotherCommit(t *testing.T) {
	server, _ := remote(t)
	err := (Fetcher{server, 1, 0}).Fetch(t.Context(), "o/r", "HEAD", t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "not the pinned") {
		t.Fatalf("got %v", err)
	}
}
