package git

import (
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRemoteRefSHA_SnapshotListsDestinationOnce(t *testing.T) {
	binDir := t.TempDir()
	argsFile := filepath.Join(t.TempDir(), "git-args")
	script := `#!/bin/sh
printf '%s\n' "$*" >> "$GIT_ARGS_FILE"
case "$*" in
*ls-remote*) printf 'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa\trefs/heads/develop\nbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb\trefs/tags/v1.0.0\ncccccccccccccccccccccccccccccccccccccccc\trefs/tags/v1.0.0^{}\n' ;;
*) echo git@example.com:team/svc.git ;;
esac
`
	if err := os.WriteFile(filepath.Join(binDir, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("GIT_ARGS_FILE", argsFile)

	client := NewCommandClient(slog.Default())
	ctx := WithRemoteRefSnapshot(t.Context())
	for ref, want := range map[string]string{
		"refs/heads/develop":     "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		"refs/tags/v1.0.0^{}":    "cccccccccccccccccccccccccccccccccccccccc",
		"refs/heads/release/1.0": "",
	} {
		if got, err := client.RemoteRefSHA(ctx, "/repo", ref); err != nil || got != want {
			t.Fatalf("RemoteRefSHA(%s) = %q, %v; want %q", ref, got, err, want)
		}
	}
	if got, err := client.RemoteRefSHAAt(WithRemoteRefSnapshot(ctx), "/repo", "/captured.git", "refs/tags/v1.0.0"); err != nil || got != "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb" {
		t.Fatalf("RemoteRefSHAAt() = %q, %v", got, err)
	}

	args, _ := os.ReadFile(argsFile)
	var lsRemote []string
	for line := range strings.SplitSeq(strings.TrimSpace(string(args)), "\n") {
		if strings.Contains(line, "ls-remote") {
			lsRemote = append(lsRemote, line)
		}
	}
	if len(lsRemote) != 2 || lsRemote[0] != "-C /repo ls-remote --heads --tags origin" ||
		!strings.Contains(lsRemote[1], "ls-remote --heads --tags -- ") || !strings.HasSuffix(lsRemote[1], ":/captured.git") {
		t.Fatalf("ls-remote calls = %q, want one listing per destination", lsRemote)
	}
}
