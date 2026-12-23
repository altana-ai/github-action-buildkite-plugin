// Package fetch downloads an action at a pinned commit.
package fetch

import (
	"bytes"
	"context"
	"fmt"
	"math/rand/v2"
	"os"
	"os/exec"
	"strings"
	"time"
)

type Fetcher struct {
	ServerURL string
	Attempts  int
	Backoff   time.Duration
}

func (f Fetcher) Fetch(ctx context.Context, repository, sha, dir string) error {
	if _, err := git(ctx, dir, "init", "-q"); err != nil {
		return err
	}
	var err error
	for attempt := range f.Attempts {
		if attempt > 0 {
			delay := f.Backoff << (attempt - 1)
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(delay/2 + rand.N(delay/2+1)):
			}
		}
		if _, err = git(ctx, dir, "fetch", "-q", "--no-tags", "--depth=1", f.ServerURL+"/"+repository, sha); err == nil {
			break
		}
	}
	if err != nil {
		return fmt.Errorf("fetching %s@%s after %d attempts: %w", repository, sha, f.Attempts, err)
	}
	if _, err := git(ctx, dir, "checkout", "-q", "--detach", "FETCH_HEAD"); err != nil {
		return err
	}
	head, err := git(ctx, dir, "rev-parse", "HEAD")
	if err != nil {
		return err
	}
	if head != sha {
		return fmt.Errorf("%s resolved to commit %s, not the pinned %s", repository, head, sha)
	}
	return nil
}

func git(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(stderr.String()))
	}
	return strings.TrimSpace(string(out)), nil
}
