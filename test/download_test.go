package test

import (
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestHookDownloadsVerifiedBinary(t *testing.T) {
	asset := "github-action_" + runtime.GOOS + "_" + runtime.GOARCH
	binary := "#!/bin/bash\necho ran\n"
	good := fmt.Sprintf("%x", sha256.Sum256([]byte(binary)))
	hook, err := os.ReadFile("../hooks/command")
	if err != nil {
		t.Fatal(err)
	}
	tests := map[string]struct{ checksums, want string }{
		"match":    {good + "  " + asset, "ran"},
		"mismatch": {strings.Repeat("0", 64) + "  " + asset, "does not match checksums.txt"},
		"missing":  {good + "  other", "no release binary for " + asset},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			write(t, filepath.Join(root, "plugin", "hooks", "command"), string(hook), 0o700)
			write(t, filepath.Join(root, "plugin", "VERSION"), "1.2.3\n", 0o600)
			write(t, filepath.Join(root, "plugin", "checksums.txt"), tt.checksums+"\n", 0o600)
			write(t, filepath.Join(root, "releases", "v1.2.3", asset), binary, 0o600)
			run := func(releases string) (string, error) {
				cmd := exec.Command(filepath.Join(root, "plugin", "hooks", "command"))
				cmd.Env = append(os.Environ(), "GITHUB_ACTION_PLUGIN_RELEASES=file://"+filepath.Join(root, releases))
				out, err := cmd.CombinedOutput()
				return string(out), err
			}
			out, err := run("releases")
			contains(t, "log", out, tt.want)
			if (err == nil) != (name == "match") {
				t.Errorf("error = %v", err)
			}
			if name == "match" {
				out, err = run("gone")
				if err != nil || strings.Contains(out, "Downloading") {
					t.Errorf("the cached binary was not reused: %v\n%s", err, out)
				}
			}
			if leftovers, _ := filepath.Glob(filepath.Join(root, "plugin", "bin", ".download.*")); len(leftovers) > 0 {
				t.Errorf("left %v", leftovers)
			}
		})
	}
}
