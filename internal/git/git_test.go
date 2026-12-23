package git

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/D1ssolve/wtui/internal/domain"
)

func TestParseWorktreeListPorcelain(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		input string
		want  []WorktreeEntry
	}{
		{
			name: "locked worktree",
			input: `worktree /path/to/locked
HEAD aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa
branch refs/heads/release/1.2.3
locked reason with spaces

`,
			want: []WorktreeEntry{
				{Path: "/path/to/locked", HEAD: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Branch: "refs/heads/release/1.2.3", Locked: true},
			},
		},
		{
			name:  "empty input returns empty slice",
			input: "",
			want:  nil,
		},
		{
			name:  "whitespace-only input returns empty slice",
			input: "   \n\n  ",
			want:  nil,
		},
		{
			name: "single main worktree with branch",
			input: `worktree /path/to/main
HEAD abc123def456abc123def456abc123def456abc123
branch refs/heads/main

`,
			want: []WorktreeEntry{
				{Path: "/path/to/main", HEAD: "abc123def456abc123def456abc123def456abc123", Branch: "refs/heads/main"},
			},
		},
		{
			name: "detached HEAD worktree",
			input: `worktree /path/to/detached
HEAD deadbeefdeadbeefdeadbeefdeadbeefdeadbeef
detached

`,
			want: []WorktreeEntry{
				{Path: "/path/to/detached", HEAD: "deadbeefdeadbeefdeadbeefdeadbeefdeadbeef", Branch: "(detached)"},
			},
		},
		{
			name: "multiple worktrees",
			input: `worktree /path/to/main
HEAD aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa
branch refs/heads/main

worktree /path/to/feature
HEAD bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb
branch refs/heads/feature/IN-6748

worktree /path/to/detached
HEAD cccccccccccccccccccccccccccccccccccccccc
detached

`,
			want: []WorktreeEntry{
				{Path: "/path/to/main", HEAD: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Branch: "refs/heads/main"},
				{Path: "/path/to/feature", HEAD: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", Branch: "refs/heads/feature/IN-6748"},
				{Path: "/path/to/detached", HEAD: "cccccccccccccccccccccccccccccccccccccccc", Branch: "(detached)"},
			},
		},
		{
			name: "bare repo annotation is ignored (only worktree/HEAD/branch/detached parsed)",
			input: `worktree /path/to/bare.git
HEAD 0000000000000000000000000000000000000000
bare

`,

			want: []WorktreeEntry{
				{Path: "/path/to/bare.git", HEAD: "0000000000000000000000000000000000000000", Branch: ""},
			},
		},
		{
			name: "no trailing blank line still parses last entry",
			input: `worktree /path/to/main
HEAD aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa
branch refs/heads/main`,
			want: []WorktreeEntry{
				{Path: "/path/to/main", HEAD: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Branch: "refs/heads/main"},
			},
		},
		{
			name:  "windows CRLF line endings are handled",
			input: "worktree /path/to/main\r\nHEAD aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa\r\nbranch refs/heads/main\r\n\r\n",
			want: []WorktreeEntry{
				{Path: "/path/to/main", HEAD: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Branch: "refs/heads/main"},
			},
		},
	}

	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := parseWorktreeListPorcelain(tc.input)
			if !worktreeSlicesEqual(got, tc.want) {
				t.Errorf("parseWorktreeListPorcelain() =\n  %+v\nwant\n  %+v", got, tc.want)
			}
		})
	}
}

func TestPushURL_UsesPushGetURL(t *testing.T) {
	binDir := t.TempDir()
	argsFile := filepath.Join(t.TempDir(), "git-args")
	fakeGit := filepath.Join(binDir, "git")
	script := `#!/bin/sh
printf '%s\n' "$*" > "$GIT_ARGS_FILE"
printf 'git@gitlab.com:group/svc.git\n'
`
	if err := os.WriteFile(fakeGit, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("GIT_ARGS_FILE", argsFile)

	got, err := NewCommandClient(slog.Default()).PushURL(t.Context(), "/repo", "origin")
	if err != nil || got != "git@gitlab.com:group/svc.git" {
		t.Fatalf("PushURL() = %q, %v", got, err)
	}
	args, _ := os.ReadFile(argsFile)
	if want := "-C /repo remote get-url --push --all origin\n"; string(args) != want {
		t.Fatalf("args = %q, want %q", args, want)
	}
}

func TestPushURL_MultiplePushURLsFailClosed(t *testing.T) {
	binDir := t.TempDir()
	fakeGit := filepath.Join(binDir, "git")
	script := `#!/bin/sh
printf 'git@gitlab.com:group/a.git\ngit@gitlab.com:group/b.git\n'
`
	if err := os.WriteFile(fakeGit, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	if _, err := NewCommandClient(slog.Default()).PushURL(t.Context(), "/repo", "origin"); err == nil {
		t.Fatal("PushURL() error = nil, want fail-closed error for multiple push URLs")
	}
}

func TestRemoteRefSHA_ParsesExactRef(t *testing.T) {
	binDir := t.TempDir()
	argsFile := filepath.Join(t.TempDir(), "git-args")
	fakeGit := filepath.Join(binDir, "git")
	script := `#!/bin/sh
printf '%s\n' "$*" > "$GIT_ARGS_FILE"
printf 'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa\trefs/tags/v1.2.3^{}\n'
`
	if err := os.WriteFile(fakeGit, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("GIT_ARGS_FILE", argsFile)

	got, err := NewCommandClient(slog.Default()).RemoteRefSHA(t.Context(), "/repo", "refs/tags/v1.2.3^{}")
	if err != nil || got != "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" {
		t.Fatalf("RemoteRefSHA() = %q, %v", got, err)
	}
	args, _ := os.ReadFile(argsFile)
	if want := "-C /repo ls-remote origin refs/tags/v1.2.3^{}\n"; string(args) != want {
		t.Fatalf("args = %q, want %q", args, want)
	}
}

func TestDeleteBranchIfUnchanged_UsesExpectedSHA(t *testing.T) {
	assertGitArgs(t, func(client *CommandClient) error {
		return client.DeleteBranchIfUnchanged(t.Context(), "/repo", "feature/ABC-1", "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")
	}, "-C /repo update-ref --no-deref -d refs/heads/feature/ABC-1 aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa\n")
}

func TestDeleteRemoteTaskRef_UsesExactLease(t *testing.T) {
	assertGitArgs(t, func(client *CommandClient) error {
		return client.DeleteRemoteRefIfUnchanged(t.Context(), "/repo", "/approved.git", "refs/heads/feature/ABC-1", "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")
	}, "-C /repo -c url..insteadOf=<pin> -c url..pushInsteadOf=<pin> push --force-with-lease=refs/heads/feature/ABC-1:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa -- <pin>/approved.git :refs/heads/feature/ABC-1\n")
}

func TestPushRefWithLease_AbsentTargetUsesEmptyExpectLease(t *testing.T) {
	assertGitArgs(t, func(client *CommandClient) error {
		return client.PushRefWithLease(
			t.Context(),
			"/repo",
			"git@gitlab.com:group/repo.git",
			"refs/heads/feature/ABC-1",
			"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
			"refs/heads/feature/ABC-1",
			"",
		)
	}, "-C /repo -c url..insteadOf=<pin> -c url..pushInsteadOf=<pin> push --force-with-lease=refs/heads/feature/ABC-1: -- <pin>git@gitlab.com:group/repo.git bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb:refs/heads/feature/ABC-1\n")
}

func TestPushRefWithLease_RejectsInvalidArguments(t *testing.T) {
	client := NewCommandClient(slog.Default())
	const oid = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"

	cases := []struct {
		name      string
		remoteURL string
		targetRef string
		leaseRef  string
		exactOID  string
		leaseOID  string
	}{
		{name: "empty remote URL", remoteURL: "", targetRef: "refs/heads/feature/ABC-1", leaseRef: "refs/heads/feature/ABC-1", exactOID: oid},
		{name: "blank remote URL", remoteURL: "   ", targetRef: "refs/heads/feature/ABC-1", leaseRef: "refs/heads/feature/ABC-1", exactOID: oid},
		{name: "option-like remote URL", remoteURL: "--upload-pack=touch /tmp/pwned", targetRef: "refs/heads/feature/ABC-1", leaseRef: "refs/heads/feature/ABC-1", exactOID: oid},
		{name: "target ref not full ref", remoteURL: "git@gitlab.com:group/repo.git", targetRef: "feature/ABC-1", leaseRef: "refs/heads/feature/ABC-1", exactOID: oid},
		{name: "target ref traversal", remoteURL: "git@gitlab.com:group/repo.git", targetRef: "refs/heads/../evil", leaseRef: "refs/heads/feature/ABC-1", exactOID: oid},
		{name: "lease ref not full ref", remoteURL: "git@gitlab.com:group/repo.git", targetRef: "refs/heads/feature/ABC-1", leaseRef: "feature/ABC-1", exactOID: oid},
		{name: "lease ref symbolic", remoteURL: "git@gitlab.com:group/repo.git", targetRef: "refs/heads/feature/ABC-1", leaseRef: "refs/heads/HEAD", exactOID: oid},
		{name: "invalid exact OID", remoteURL: "git@gitlab.com:group/repo.git", targetRef: "refs/heads/feature/ABC-1", leaseRef: "refs/heads/feature/ABC-1", exactOID: "not-a-sha"},
		{name: "invalid lease OID", remoteURL: "git@gitlab.com:group/repo.git", targetRef: "refs/heads/feature/ABC-1", leaseRef: "refs/heads/feature/ABC-1", exactOID: oid, leaseOID: "zzz"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := client.PushRefWithLease(t.Context(), "/repo", tc.remoteURL, tc.targetRef, tc.exactOID, tc.leaseRef, tc.leaseOID); err == nil {
				t.Fatal("PushRefWithLease() error = nil, want validation error")
			}
		})
	}
}

func TestMoveWorktree_UsesExpectedArgv(t *testing.T) {
	assertGitArgs(t, func(client *CommandClient) error {
		return client.MoveWorktree(t.Context(), "/repo", "/staging/svc", "/tasks/APP-1/svc")
	}, "-C /repo worktree move /staging/svc /tasks/APP-1/svc\n")
}

func TestRepairWorktree_UsesExpectedArgv(t *testing.T) {
	assertGitArgs(t, func(client *CommandClient) error {
		return client.RepairWorktree(t.Context(), "/repo", "/tasks/APP-1/svc")
	}, "-C /repo worktree repair /tasks/APP-1/svc\n")
}

func assertGitArgs(t *testing.T, invoke func(*CommandClient) error, want string) {
	t.Helper()
	binDir := t.TempDir()
	argsFile := filepath.Join(t.TempDir(), "git-args")
	fakeGit := filepath.Join(binDir, "git")
	if err := os.WriteFile(fakeGit, []byte("#!/bin/sh\nprintf '%s\\n' \"$*\" > \"$GIT_ARGS_FILE\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("GIT_ARGS_FILE", argsFile)
	if err := invoke(NewCommandClient(slog.Default())); err != nil {
		t.Fatal(err)
	}
	args, _ := os.ReadFile(argsFile)
	if normalizePinnedArgs(string(args)) != want {
		t.Fatalf("args = %q, want %q", args, want)
	}
}

func worktreeSlicesEqual(a, b []WorktreeEntry) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestExecError_Error(t *testing.T) {
	t.Parallel()

	e := &ExecError{
		Argv:     []string{"git", "-C", "/repo", "status"},
		ExitCode: 128,
		Stderr:   "fatal: not a git repository\n",
	}
	got := e.Error()
	if !strings.Contains(got, "128") {
		t.Errorf("expected exit code in error message, got: %q", got)
	}
	if !strings.Contains(got, "fatal: not a git repository") {
		t.Errorf("expected stderr in error message, got: %q", got)
	}
}

func TestExecError_ErrorNoStderr(t *testing.T) {
	t.Parallel()

	e := &ExecError{
		Argv:     []string{"git", "status"},
		ExitCode: 1,
		Stderr:   "",
	}
	got := e.Error()
	if !strings.Contains(got, "exit 1") {
		t.Errorf("expected 'exit 1' in error message, got: %q", got)
	}
}

func TestExecError_Is_SentinelCheck(t *testing.T) {
	t.Parallel()

	e := &ExecError{Argv: []string{"git"}, ExitCode: 1, Stderr: ""}

	if !errors.Is(e, ErrExec) {
		t.Error("errors.Is(execErr, ErrExec) should return true")
	}

	wrapped := &wrappedErr{inner: e}
	if !errors.Is(wrapped, ErrExec) {
		t.Error("errors.Is(wrapped execErr, ErrExec) should return true through chain")
	}
}

func TestCommandClient_RemoteBranchExistsUsesLiveRemoteLookup(t *testing.T) {
	binDir := t.TempDir()
	argsFile := filepath.Join(t.TempDir(), "git-args")
	fakeGit := filepath.Join(binDir, "git")
	script := `#!/bin/sh
printf '%s\n' "$*" >> "$GIT_ARGS_FILE"
[ "$3" = ls-remote ] && printf 'abc\trefs/heads/feature/ABC-123\n'
exit 0
`
	if err := os.WriteFile(fakeGit, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake git: %v", err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("GIT_ARGS_FILE", argsFile)

	client := NewCommandClient(slog.New(slog.NewTextHandler(os.Stderr, nil)))
	exists, err := client.RemoteBranchExists(t.Context(), "/repo", "feature/ABC-123")
	if err != nil {
		t.Fatalf("RemoteBranchExists returned error: %v", err)
	}
	if !exists {
		t.Fatal("RemoteBranchExists = false, want true")
	}

	args, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatalf("read args file: %v", err)
	}
	want := "-C /repo remote get-url origin\n-C /repo ls-remote --exit-code --heads origin refs/heads/feature/ABC-123\n"
	if string(args) != want {
		t.Fatalf("git args = %q, want %q", string(args), want)
	}
}

func TestCommandClient_RemoteBranchExistsReturnsFalseWhenLiveRemoteHasNoMatch(t *testing.T) {
	binDir := t.TempDir()
	fakeGit := filepath.Join(binDir, "git")
	script := `#!/bin/sh
[ "$3" = remote ] && exit 0
exit 2
`
	if err := os.WriteFile(fakeGit, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake git: %v", err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	client := NewCommandClient(slog.New(slog.NewTextHandler(os.Stderr, nil)))
	exists, err := client.RemoteBranchExists(t.Context(), "/repo", "feature/missing")
	if err != nil {
		t.Fatalf("RemoteBranchExists returned error: %v", err)
	}
	if exists {
		t.Fatal("RemoteBranchExists = true, want false")
	}
}

// cloneOfBareOrigin returns a clone of a real bare origin holding develop (its
// HEAD) and branches; the clone has refs/remotes/origin/HEAD.
func cloneOfBareOrigin(t *testing.T, branches ...string) string {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	root := t.TempDir()
	run := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.invalid"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	origin, seed, clone := filepath.Join(root, "origin.git"), filepath.Join(root, "seed"), filepath.Join(root, "clone")
	run(root, "init", "--bare", origin)
	run(root, "init", "-b", "develop", seed)
	run(seed, "commit", "--allow-empty", "-m", "init")
	for _, branch := range branches {
		run(seed, "branch", branch)
	}
	run(seed, append([]string{"push", origin, "develop"}, branches...)...)
	run(origin, "symbolic-ref", "HEAD", "refs/heads/develop")
	run(root, "clone", origin, clone)
	return clone
}

func TestCommandClient_RemoteBranchExistsMatchesExactBranchOnRealOrigin(t *testing.T) {
	clone := cloneOfBareOrigin(t, "archive/release/9.9.9", "release/9.9.8")
	client := NewCommandClient(slog.New(slog.NewTextHandler(os.Stderr, nil)))

	for branch, want := range map[string]bool{
		"release/9.9.9":         false,
		"9.9.9":                 false,
		"release/*":             false,
		"release/9.9.8":         true,
		"archive/release/9.9.9": true,
	} {
		got, err := client.RemoteBranchExists(t.Context(), clone, branch)
		if err != nil || got != want {
			t.Errorf("RemoteBranchExists(%q) = %v, %v; want %v", branch, got, err, want)
		}
	}
}

func TestCommandClient_ListRemoteBranchesReadsTrackingRefsWithoutHEAD(t *testing.T) {
	clone := cloneOfBareOrigin(t, "hotfix/x", "release/3.5.0")

	client := NewCommandClient(slog.New(slog.NewTextHandler(os.Stderr, nil)))
	got, err := client.ListRemoteBranches(t.Context(), clone)

	if err != nil {
		t.Fatalf("ListRemoteBranches: %v", err)
	}
	if want := []string{"develop", "hotfix/x", "release/3.5.0"}; !slices.Equal(got, want) {
		t.Fatalf("ListRemoteBranches = %q, want %q", got, want)
	}
}

func TestCommandClient_ListLocalFilesCombinesUntrackedAndIgnored(t *testing.T) {
	binDir := t.TempDir()
	fakeGit := filepath.Join(binDir, "git")
	script := `#!/bin/sh
case "$*" in
  *"--ignored"*) printf '.claude/settings.json\0shared file.txt\0' ;;
  *) printf 'src/appsettings.Development.json\0shared file.txt\0' ;;
esac
`
	if err := os.WriteFile(fakeGit, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake git: %v", err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	client := NewCommandClient(slog.New(slog.NewTextHandler(os.Stderr, nil)))
	got, err := client.ListLocalFiles(t.Context(), "/repo")
	if err != nil {
		t.Fatalf("ListLocalFiles() error: %v", err)
	}
	want := []string{".claude/settings.json", "shared file.txt", "src/appsettings.Development.json"}
	if !slices.Equal(got, want) {
		t.Fatalf("ListLocalFiles() = %q, want %q", got, want)
	}
}

type wrappedErr struct{ inner error }

func (w *wrappedErr) Error() string { return w.inner.Error() }
func (w *wrappedErr) Unwrap() error { return w.inner }

func TestCommandClient_RepoStatusParsesPorcelainV2(t *testing.T) {
	binDir := t.TempDir()
	argsFile := filepath.Join(t.TempDir(), "git-args")
	fakeGit := filepath.Join(binDir, "git")
	script := `#!/bin/sh
if [ "$4" = "status" ]; then
  printf '# branch.head feature/ABC-123\0# branch.upstream origin/feature/ABC-123\0# branch.ab +2 -1\0u UU N... 100644 100644 100644 100644 abc123 def456 fedcba conflict.txt\0? untracked.txt\0'
fi
printf '%s\n' "$*" >> "$GIT_ARGS_FILE"
exit 0
`
	if err := os.WriteFile(fakeGit, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake git: %v", err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("GIT_ARGS_FILE", argsFile)

	client := NewCommandClient(slog.New(slog.NewTextHandler(os.Stderr, nil)))
	status, err := client.RepoStatus(t.Context(), "/repo")
	if err != nil {
		t.Fatalf("RepoStatus returned error: %v", err)
	}

	if status.Branch != "feature/ABC-123" {
		t.Fatalf("Branch = %q, want %q", status.Branch, "feature/ABC-123")
	}
	if status.Upstream != "origin/feature/ABC-123" {
		t.Fatalf("Upstream = %q, want %q", status.Upstream, "origin/feature/ABC-123")
	}
	if status.Ahead != 2 || status.Behind != 1 {
		t.Fatalf("Ahead/Behind = %d/%d, want 2/1", status.Ahead, status.Behind)
	}
	if len(status.ChangedEntries) != 1 {
		t.Fatalf("ChangedEntries len = %d, want 1", len(status.ChangedEntries))
	}
	if status.ChangedEntries[0].XY != "UU" || status.ChangedEntries[0].Path != "conflict.txt" {
		t.Fatalf("first entry = %+v, want XY=UU Path=conflict.txt", status.ChangedEntries[0])
	}
	if len(status.ConflictPaths) != 1 || status.ConflictPaths[0] != "conflict.txt" {
		t.Fatalf("ConflictPaths = %+v, want [conflict.txt]", status.ConflictPaths)
	}
	if len(status.UntrackedPaths) != 1 || status.UntrackedPaths[0] != "untracked.txt" {
		t.Fatalf("UntrackedPaths = %+v, want [untracked.txt]", status.UntrackedPaths)
	}

	args, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatalf("read args file: %v", err)
	}
	want := "-C /repo --no-optional-locks status --porcelain=v2 --branch -z\n"
	if string(args) != want {
		t.Fatalf("git args = %q, want %q", string(args), want)
	}
}

func TestCommandClient_RepoStatusContextCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	client := NewCommandClient(slog.New(slog.NewTextHandler(os.Stderr, nil)))
	_, err := client.RepoStatus(ctx, "/repo")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("RepoStatus error = %v, want context.Canceled", err)
	}
}

func TestCommandClient_OperationStateDetectsInterruptedOps(t *testing.T) {
	binDir := t.TempDir()
	fakeGit := filepath.Join(binDir, "git")
	worktreeGitDir := t.TempDir()
	script := `#!/bin/sh
if [ "$3" = "rev-parse" ] && [ "$4" = "--git-path" ]; then
  printf '%s/%s' "$WORKTREE_GIT_DIR" "$5"
  exit 0
fi
exit 1
`
	if err := os.WriteFile(fakeGit, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake git: %v", err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("WORKTREE_GIT_DIR", worktreeGitDir)

	for _, name := range []string{"MERGE_HEAD", "CHERRY_PICK_HEAD", "REVERT_HEAD", "BISECT_LOG"} {
		if err := os.WriteFile(filepath.Join(worktreeGitDir, name), []byte("x"), 0o600); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	if err := os.Mkdir(filepath.Join(worktreeGitDir, "rebase-merge"), 0o755); err != nil {
		t.Fatalf("mkdir rebase-merge: %v", err)
	}
	if err := os.Mkdir(filepath.Join(worktreeGitDir, "rebase-apply"), 0o755); err != nil {
		t.Fatalf("mkdir rebase-apply: %v", err)
	}

	client := NewCommandClient(slog.New(slog.NewTextHandler(os.Stderr, nil)))
	states, err := client.OperationState(t.Context(), "/repo")
	if err != nil {
		t.Fatalf("OperationState returned error: %v", err)
	}

	want := []domain.RepoState{
		domain.RepoStateMerging,
		domain.RepoStateRebasing,
		domain.RepoStateCherryPick,
		domain.RepoStateReverting,
		domain.RepoStateBisect,
	}
	for _, state := range want {
		if !slices.Contains(states, state) {
			t.Fatalf("states = %+v, missing %v", states, state)
		}
	}

	rebaseCount := 0
	for _, state := range states {
		if state == domain.RepoStateRebasing {
			rebaseCount++
		}
	}
	if rebaseCount != 1 {
		t.Fatalf("RepoStateRebasing count = %d, want 1", rebaseCount)
	}
}

func TestCommandClient_IsAncestorMapsExitCodes(t *testing.T) {
	tests := []struct {
		name      string
		exitCode  string
		want      bool
		wantError bool
	}{
		{name: "exit 0 means ancestor", exitCode: "0", want: true},
		{name: "exit 1 means not ancestor", exitCode: "1", want: false},
		{name: "exit 2 returns error", exitCode: "2", wantError: true},
	}

	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			binDir := t.TempDir()
			fakeGit := filepath.Join(binDir, "git")
			script := `#!/bin/sh
exit "$GIT_EXIT_CODE"
`
			if err := os.WriteFile(fakeGit, []byte(script), 0o755); err != nil {
				t.Fatalf("write fake git: %v", err)
			}
			t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
			t.Setenv("GIT_EXIT_CODE", tc.exitCode)

			client := NewCommandClient(slog.New(slog.NewTextHandler(os.Stderr, nil)))
			got, err := client.IsAncestor(t.Context(), "/repo", "main", "feature")
			if tc.wantError {
				if err == nil {
					t.Fatalf("IsAncestor error = nil, want error")
				}
				return
			}
			if err != nil {
				t.Fatalf("IsAncestor returned error: %v", err)
			}
			if got != tc.want {
				t.Fatalf("IsAncestor = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestCommandClient_CreateTagUsesAnnotatedTag(t *testing.T) {
	binDir := t.TempDir()
	argsFile := filepath.Join(t.TempDir(), "git-args")
	fakeGit := filepath.Join(binDir, "git")
	script := `#!/bin/sh
printf '%s\n' "$*" >> "$GIT_ARGS_FILE"
exit 0
`
	if err := os.WriteFile(fakeGit, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake git: %v", err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("GIT_ARGS_FILE", argsFile)

	client := NewCommandClient(slog.New(slog.NewTextHandler(os.Stderr, nil)))
	if err := client.CreateTag(t.Context(), "/repo", "v1.2.0", "main", "Release v1.2.0"); err != nil {
		t.Fatalf("CreateTag returned error: %v", err)
	}

	args, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatalf("read args file: %v", err)
	}
	want := "-C /repo tag -a -m Release v1.2.0 -- v1.2.0 main\n"
	if string(args) != want {
		t.Fatalf("git args = %q, want %q", string(args), want)
	}
}

func TestCommandClient_CreateTagRejectsInvalidTagBeforeMutation(t *testing.T) {
	binDir := t.TempDir()
	argsFile := filepath.Join(t.TempDir(), "git-args")
	fakeGit := filepath.Join(binDir, "git")
	script := `#!/bin/sh
printf '%s\n' "$*" >> "$GIT_ARGS_FILE"
exit 0
`
	if err := os.WriteFile(fakeGit, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake git: %v", err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("GIT_ARGS_FILE", argsFile)

	client := NewCommandClient(slog.New(slog.NewTextHandler(os.Stderr, nil)))
	for _, tag := range []string{"", "refs/heads/x", "bad tag", "v1..0", "x^{}"} {
		if err := client.CreateTag(t.Context(), "/repo", tag, "main", "msg"); err == nil {
			t.Fatalf("CreateTag(%q) error = nil, want rejection", tag)
		}
	}

	if _, err := os.Stat(argsFile); !os.IsNotExist(err) {
		t.Fatalf("git was invoked for invalid tags: %v", err)
	}
}

func TestCommandClient_PushTagPushesCapturedOIDToTagRef(t *testing.T) {
	binDir := t.TempDir()
	argsFile := filepath.Join(t.TempDir(), "git-args")
	fakeGit := filepath.Join(binDir, "git")
	script := `#!/bin/sh
printf '%s\n' "$*" >> "$GIT_ARGS_FILE"
exit 0
`
	if err := os.WriteFile(fakeGit, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake git: %v", err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("GIT_ARGS_FILE", argsFile)

	client := NewCommandClient(slog.New(slog.NewTextHandler(os.Stderr, nil)))
	oid := strings.Repeat("a", 40)
	const remoteURL = "git@gitlab.com:group/repo.git"
	if err := client.PushTag(t.Context(), "/repo", remoteURL, "v1.2.0", oid); err != nil {
		t.Fatalf("PushTag returned error: %v", err)
	}

	args, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatalf("read args file: %v", err)
	}
	want := "-C /repo -c url..insteadOf=<pin> -c url..pushInsteadOf=<pin> push -- <pin>" + remoteURL + " " + oid + ":refs/tags/v1.2.0\n"
	if normalizePinnedArgs(string(args)) != want {
		t.Fatalf("git args = %q, want %q", string(args), want)
	}
}

func TestCommandClient_PushTagRejectsInvalidInputBeforeMutation(t *testing.T) {
	binDir := t.TempDir()
	argsFile := filepath.Join(t.TempDir(), "git-args")
	fakeGit := filepath.Join(binDir, "git")
	script := `#!/bin/sh
printf '%s\n' "$*" >> "$GIT_ARGS_FILE"
exit 0
`
	if err := os.WriteFile(fakeGit, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake git: %v", err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("GIT_ARGS_FILE", argsFile)

	client := NewCommandClient(slog.New(slog.NewTextHandler(os.Stderr, nil)))
	oid := strings.Repeat("a", 40)
	for _, tc := range []struct {
		name      string
		remoteURL string
		tag       string
		oid       string
	}{
		{name: "empty remote URL", remoteURL: "", tag: "v1.2.0", oid: oid},
		{name: "blank remote URL", remoteURL: "  ", tag: "v1.2.0", oid: oid},
		{name: "option-like remote URL", remoteURL: "--force", tag: "v1.2.0", oid: oid},
		{name: "empty tag", remoteURL: "git@gitlab.com:group/repo.git", tag: "", oid: oid},
		{name: "tag is full ref", remoteURL: "git@gitlab.com:group/repo.git", tag: "refs/heads/x", oid: oid},
		{name: "bad tag", remoteURL: "git@gitlab.com:group/repo.git", tag: "bad tag", oid: oid},
		{name: "empty OID", remoteURL: "git@gitlab.com:group/repo.git", tag: "v1.2.0", oid: ""},
		{name: "short OID", remoteURL: "git@gitlab.com:group/repo.git", tag: "v1.2.0", oid: "short"},
		{name: "non-hex OID", remoteURL: "git@gitlab.com:group/repo.git", tag: "v1.2.0", oid: "zzz" + strings.Repeat("a", 37)},
	} {
		if err := client.PushTag(t.Context(), "/repo", tc.remoteURL, tc.tag, tc.oid); err == nil {
			t.Fatalf("PushTag(%s) error = nil, want rejection", tc.name)
		}
	}

	if _, err := os.Stat(argsFile); !os.IsNotExist(err) {
		t.Fatalf("git was invoked for invalid input: %v", err)
	}
}

func TestCommandClient_DeleteTagUsesDeleteFlag(t *testing.T) {
	binDir := t.TempDir()
	argsFile := filepath.Join(t.TempDir(), "git-args")
	fakeGit := filepath.Join(binDir, "git")
	script := `#!/bin/sh
printf '%s\n' "$*" >> "$GIT_ARGS_FILE"
exit 0
`
	if err := os.WriteFile(fakeGit, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake git: %v", err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("GIT_ARGS_FILE", argsFile)

	client := NewCommandClient(slog.New(slog.NewTextHandler(os.Stderr, nil)))
	if err := client.DeleteTag(t.Context(), "/repo", "v1.2.0"); err != nil {
		t.Fatalf("DeleteTag returned error: %v", err)
	}

	args, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatalf("read args file: %v", err)
	}
	want := "-C /repo tag -d -- v1.2.0\n"
	if string(args) != want {
		t.Fatalf("git args = %q, want %q", string(args), want)
	}
}

func TestCommandClient_DeleteTagRejectsInvalidTagBeforeMutation(t *testing.T) {
	binDir := t.TempDir()
	argsFile := filepath.Join(t.TempDir(), "git-args")
	fakeGit := filepath.Join(binDir, "git")
	script := `#!/bin/sh
printf '%s\n' "$*" >> "$GIT_ARGS_FILE"
exit 0
`
	if err := os.WriteFile(fakeGit, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake git: %v", err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("GIT_ARGS_FILE", argsFile)

	client := NewCommandClient(slog.New(slog.NewTextHandler(os.Stderr, nil)))
	for _, tag := range []string{"", "refs/heads/x", "bad tag", "v1..0"} {
		if err := client.DeleteTag(t.Context(), "/repo", tag); err == nil {
			t.Fatalf("DeleteTag(%q) error = nil, want rejection", tag)
		}
	}

	if _, err := os.Stat(argsFile); !os.IsNotExist(err) {
		t.Fatalf("git was invoked for invalid tags: %v", err)
	}
}

func TestCommandClient_DeleteTagIfUnchangedUsesUpdateRefLease(t *testing.T) {
	binDir := t.TempDir()
	argsFile := filepath.Join(t.TempDir(), "git-args")
	fakeGit := filepath.Join(binDir, "git")
	script := `#!/bin/sh
printf '%s\n' "$*" >> "$GIT_ARGS_FILE"
exit 0
`
	if err := os.WriteFile(fakeGit, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake git: %v", err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("GIT_ARGS_FILE", argsFile)

	client := NewCommandClient(slog.New(slog.NewTextHandler(os.Stderr, nil)))
	oid := strings.Repeat("b", 40)
	if err := client.DeleteTagIfUnchanged(t.Context(), "/repo", "v1.2.0", oid); err != nil {
		t.Fatalf("DeleteTagIfUnchanged returned error: %v", err)
	}

	args, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatalf("read args file: %v", err)
	}
	want := "-C /repo update-ref --no-deref -d refs/tags/v1.2.0 " + oid + "\n"
	if string(args) != want {
		t.Fatalf("git args = %q, want %q", string(args), want)
	}

	for _, tc := range []struct {
		tag string
		oid string
	}{
		{tag: "bad tag", oid: oid},
		{tag: "v1.2.0", oid: "short"},
	} {
		if err := client.DeleteTagIfUnchanged(t.Context(), "/repo", tc.tag, tc.oid); err == nil {
			t.Fatalf("DeleteTagIfUnchanged(%q, %q) error = nil, want rejection", tc.tag, tc.oid)
		}
	}
}

func TestCreateBranchFromBranch(t *testing.T) {
	t.Run("uses expected argv", func(t *testing.T) {
		binDir := t.TempDir()
		argsFile := filepath.Join(t.TempDir(), "git-args")
		fakeGit := filepath.Join(binDir, "git")
		script := `#!/bin/sh
printf '%s\n' "$*" >> "$GIT_ARGS_FILE"
exit 0
`
		if err := os.WriteFile(fakeGit, []byte(script), 0o755); err != nil {
			t.Fatalf("write fake git: %v", err)
		}
		t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
		t.Setenv("GIT_ARGS_FILE", argsFile)

		client := NewCommandClient(slog.New(slog.NewTextHandler(os.Stderr, nil)))
		if err := client.CreateBranchFromBranch(t.Context(), "/repo", "release/1.2.0", "feature/ABC-123"); err != nil {
			t.Fatalf("CreateBranchFromBranch returned error: %v", err)
		}

		args, err := os.ReadFile(argsFile)
		if err != nil {
			t.Fatalf("read args file: %v", err)
		}
		want := "-C /repo branch release/1.2.0 feature/ABC-123\n"
		if string(args) != want {
			t.Fatalf("git args = %q, want %q", string(args), want)
		}
	})

	t.Run("returns ExecError on git failure", func(t *testing.T) {
		binDir := t.TempDir()
		fakeGit := filepath.Join(binDir, "git")
		script := `#!/bin/sh
printf '%s' 'fatal: branch creation failed' >&2
exit 128
`
		if err := os.WriteFile(fakeGit, []byte(script), 0o755); err != nil {
			t.Fatalf("write fake git: %v", err)
		}
		t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

		client := NewCommandClient(slog.New(slog.NewTextHandler(os.Stderr, nil)))
		err := client.CreateBranchFromBranch(t.Context(), "/repo", "release/1.2.0", "feature/ABC-123")
		if err == nil {
			t.Fatal("CreateBranchFromBranch error = nil, want error")
		}

		var execErr *ExecError
		if !errors.As(err, &execErr) {
			t.Fatalf("CreateBranchFromBranch error = %T, want *ExecError", err)
		}
		if execErr.ExitCode != 128 {
			t.Fatalf("ExitCode = %d, want 128", execErr.ExitCode)
		}
	})
}

func TestPushBranchExplicit(t *testing.T) {
	t.Run("uses expected argv", func(t *testing.T) {
		binDir := t.TempDir()
		argsFile := filepath.Join(t.TempDir(), "git-args")
		fakeGit := filepath.Join(binDir, "git")
		script := `#!/bin/sh
printf '%s\n' "$*" >> "$GIT_ARGS_FILE"
exit 0
`
		if err := os.WriteFile(fakeGit, []byte(script), 0o755); err != nil {
			t.Fatalf("write fake git: %v", err)
		}
		t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
		t.Setenv("GIT_ARGS_FILE", argsFile)

		client := NewCommandClient(slog.New(slog.NewTextHandler(os.Stderr, nil)))
		if err := client.PushBranchExplicit(t.Context(), "/worktree", "release/1.2.0"); err != nil {
			t.Fatalf("PushBranchExplicit returned error: %v", err)
		}

		args, err := os.ReadFile(argsFile)
		if err != nil {
			t.Fatalf("read args file: %v", err)
		}
		want := "-C /worktree remote get-url origin\n-C /worktree push -u origin release/1.2.0\n"
		if string(args) != want {
			t.Fatalf("git args = %q, want %q", string(args), want)
		}
	})

	t.Run("returns ExecError on git failure", func(t *testing.T) {
		binDir := t.TempDir()
		fakeGit := filepath.Join(binDir, "git")
		script := `#!/bin/sh
printf '%s' 'fatal: push failed' >&2
exit 1
`
		if err := os.WriteFile(fakeGit, []byte(script), 0o755); err != nil {
			t.Fatalf("write fake git: %v", err)
		}
		t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

		client := NewCommandClient(slog.New(slog.NewTextHandler(os.Stderr, nil)))
		err := client.PushBranchExplicit(t.Context(), "/worktree", "release/1.2.0")
		if err == nil {
			t.Fatal("PushBranchExplicit error = nil, want error")
		}

		var execErr *ExecError
		if !errors.As(err, &execErr) {
			t.Fatalf("PushBranchExplicit error = %T, want *ExecError", err)
		}
		if execErr.ExitCode != 1 {
			t.Fatalf("ExitCode = %d, want 1", execErr.ExitCode)
		}
	})
}

func TestCommandClient_MergeAbortUsesExpectedArgv(t *testing.T) {
	binDir := t.TempDir()
	argsFile := filepath.Join(t.TempDir(), "git-args")
	fakeGit := filepath.Join(binDir, "git")
	script := `#!/bin/sh
printf '%s\n' "$*" >> "$GIT_ARGS_FILE"
exit 0
`
	if err := os.WriteFile(fakeGit, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake git: %v", err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("GIT_ARGS_FILE", argsFile)

	client := NewCommandClient(slog.New(slog.NewTextHandler(os.Stderr, nil)))
	if err := client.MergeAbort(t.Context(), "/worktree"); err != nil {
		t.Fatalf("MergeAbort returned error: %v", err)
	}

	args, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatalf("read args file: %v", err)
	}
	want := "-C /worktree merge --abort\n"
	if string(args) != want {
		t.Fatalf("git args = %q, want %q", string(args), want)
	}
}

func TestCommandClient_MergeNoFFUsesExpectedArgv(t *testing.T) {
	binDir := t.TempDir()
	argsFile := filepath.Join(t.TempDir(), "git-args")
	fakeGit := filepath.Join(binDir, "git")
	script := `#!/bin/sh
printf '%s\n' "$*" >> "$GIT_ARGS_FILE"
`
	if err := os.WriteFile(fakeGit, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake git: %v", err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("GIT_ARGS_FILE", argsFile)

	client := NewCommandClient(slog.New(slog.NewTextHandler(os.Stderr, nil)))
	if err := client.MergeNoFF(t.Context(), "/repo", "origin/develop"); err != nil {
		t.Fatalf("MergeNoFF returned error: %v", err)
	}
	args, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatalf("read args file: %v", err)
	}
	want := "-C /repo merge --no-ff --no-edit origin/develop\n"
	if string(args) != want {
		t.Fatalf("git args = %q, want %q", string(args), want)
	}
}

func TestCommandClient_MergeFFOnly(t *testing.T) {
	t.Run("uses expected argv", func(t *testing.T) {
		binDir := t.TempDir()
		argsFile := filepath.Join(t.TempDir(), "git-args")
		fakeGit := filepath.Join(binDir, "git")
		script := `#!/bin/sh
printf '%s\n' "$*" >> "$GIT_ARGS_FILE"
exit 0
`
		if err := os.WriteFile(fakeGit, []byte(script), 0o755); err != nil {
			t.Fatalf("write fake git: %v", err)
		}
		t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
		t.Setenv("GIT_ARGS_FILE", argsFile)

		client := NewCommandClient(slog.New(slog.NewTextHandler(os.Stderr, nil)))
		if err := client.MergeFFOnly(t.Context(), "/repo", "origin/develop"); err != nil {
			t.Fatalf("MergeFFOnly returned error: %v", err)
		}

		args, err := os.ReadFile(argsFile)
		if err != nil {
			t.Fatalf("read args file: %v", err)
		}
		want := "-C /repo merge --ff-only origin/develop\n"
		if string(args) != want {
			t.Fatalf("git args = %q, want %q", string(args), want)
		}
	})

	t.Run("returns ExecError on git failure", func(t *testing.T) {
		binDir := t.TempDir()
		fakeGit := filepath.Join(binDir, "git")
		script := `#!/bin/sh
printf '%s' 'fatal: Not possible to fast-forward, aborting.' >&2
exit 128
`
		if err := os.WriteFile(fakeGit, []byte(script), 0o755); err != nil {
			t.Fatalf("write fake git: %v", err)
		}
		t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

		client := NewCommandClient(slog.New(slog.NewTextHandler(os.Stderr, nil)))
		err := client.MergeFFOnly(t.Context(), "/repo", "origin/develop")
		if err == nil {
			t.Fatal("MergeFFOnly error = nil, want error")
		}

		var execErr *ExecError
		if !errors.As(err, &execErr) {
			t.Fatalf("MergeFFOnly error = %T, want *ExecError", err)
		}
		if execErr.ExitCode != 128 {
			t.Fatalf("ExitCode = %d, want 128", execErr.ExitCode)
		}
	})
}

func TestCommandClient_ListTagsSortedBySemver(t *testing.T) {
	binDir := t.TempDir()
	fakeGit := filepath.Join(binDir, "git")
	script := "#!/bin/sh\n" +
		"printf 'v1.2.0|abc123|Release 1.2.0|tag\\n'\n" +
		"printf 'other-tag|def456|Other|commit\\n'\n" +
		"printf 'v1.10.0|987aaa|Release 1.10.0|tag\\n'\n" +
		"printf 'v1.3.0|444bbb|Release 1.3.0|tag\\n'\n" +
		"exit 0\n"
	if err := os.WriteFile(fakeGit, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake git: %v", err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	client := NewCommandClient(slog.New(slog.NewTextHandler(os.Stderr, nil)))
	tags, err := client.ListTags(t.Context(), "/repo")
	if err != nil {
		t.Fatalf("ListTags returned error: %v", err)
	}

	if len(tags) != 4 {
		t.Fatalf("tags len = %d, want 4", len(tags))
	}

	wantOrder := []string{"v1.10.0", "v1.3.0", "v1.2.0", "other-tag"}
	for i, want := range wantOrder {
		if tags[i].Name != want {
			t.Fatalf("tags[%d].Name = %q, want %q", i, tags[i].Name, want)
		}
	}

	if !tags[0].IsSemver || tags[3].IsSemver {
		t.Fatalf("semver flags not parsed as expected: %+v", tags)
	}
	if !tags[0].IsAnnotated || tags[3].IsAnnotated {
		t.Fatalf("annotated flags not parsed as expected: %+v", tags)
	}
}

func TestCommandClient_LatestSemverTag(t *testing.T) {
	t.Run("returns latest", func(t *testing.T) {
		binDir := t.TempDir()
		fakeGit := filepath.Join(binDir, "git")
		script := "#!/bin/sh\nprintf 'v1.2.0\\nbad-tag\\nv1.2.3\\n'\nexit 0\n"
		if err := os.WriteFile(fakeGit, []byte(script), 0o755); err != nil {
			t.Fatalf("write fake git: %v", err)
		}
		t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

		client := NewCommandClient(slog.New(slog.NewTextHandler(os.Stderr, nil)))
		tag, err := client.LatestSemverTag(t.Context(), "/repo", "main")
		if err != nil {
			t.Fatalf("LatestSemverTag returned error: %v", err)
		}
		if tag != "v1.2.3" {
			t.Fatalf("LatestSemverTag = %q, want %q", tag, "v1.2.3")
		}
	})

	t.Run("returns empty when no semver", func(t *testing.T) {
		binDir := t.TempDir()
		fakeGit := filepath.Join(binDir, "git")
		script := "#!/bin/sh\nprintf 'foo\\nbar\\n'\nexit 0\n"
		if err := os.WriteFile(fakeGit, []byte(script), 0o755); err != nil {
			t.Fatalf("write fake git: %v", err)
		}
		t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

		client := NewCommandClient(slog.New(slog.NewTextHandler(os.Stderr, nil)))
		tag, err := client.LatestSemverTag(t.Context(), "/repo", "main")
		if err != nil {
			t.Fatalf("LatestSemverTag returned error: %v", err)
		}
		if tag != "" {
			t.Fatalf("LatestSemverTag = %q, want empty string", tag)
		}
	})
}

func TestCommandClient_ResolveRef(t *testing.T) {
	t.Run("uses rev-parse and trims sha", func(t *testing.T) {
		binDir := t.TempDir()
		argsFile := filepath.Join(t.TempDir(), "git-args")
		fakeGit := filepath.Join(binDir, "git")
		script := `#!/bin/sh
printf '%s\n' "$*" >> "$GIT_ARGS_FILE"
printf 'abc123\n'
exit 0
`
		if err := os.WriteFile(fakeGit, []byte(script), 0o755); err != nil {
			t.Fatalf("write fake git: %v", err)
		}
		t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
		t.Setenv("GIT_ARGS_FILE", argsFile)

		client := NewCommandClient(slog.New(slog.NewTextHandler(os.Stderr, nil)))
		sha, err := client.ResolveRef(t.Context(), "/repo", "HEAD")
		if err != nil {
			t.Fatalf("ResolveRef returned error: %v", err)
		}
		if sha != "abc123" {
			t.Fatalf("ResolveRef sha = %q, want %q", sha, "abc123")
		}

		args, err := os.ReadFile(argsFile)
		if err != nil {
			t.Fatalf("read args file: %v", err)
		}
		want := "-C /repo rev-parse HEAD\n"
		if string(args) != want {
			t.Fatalf("git args = %q, want %q", string(args), want)
		}
	})

	t.Run("returns error on empty output", func(t *testing.T) {
		binDir := t.TempDir()
		fakeGit := filepath.Join(binDir, "git")
		script := `#!/bin/sh
exit 0
`
		if err := os.WriteFile(fakeGit, []byte(script), 0o755); err != nil {
			t.Fatalf("write fake git: %v", err)
		}
		t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

		client := NewCommandClient(slog.New(slog.NewTextHandler(os.Stderr, nil)))
		_, err := client.ResolveRef(t.Context(), "/repo", "HEAD")
		if err == nil {
			t.Fatal("ResolveRef error = nil, want error")
		}
		if got := err.Error(); !strings.Contains(got, "empty output") {
			t.Fatalf("ResolveRef error = %q, want contains %q", got, "empty output")
		}
	})
}

func TestCommandClient_RevListAheadBehind_NoUpstreamPatterns(t *testing.T) {
	tests := []string{
		"fatal: no upstream configured",
		"fatal: ambiguous argument 'origin/missing': unknown revision or path not in the working tree.",
		"fatal: origin/missing does not exist",
		"fatal: bad revision 'HEAD...origin/missing'",
	}

	for _, stderr := range tests {
		stderr := stderr
		t.Run(stderr, func(t *testing.T) {
			binDir := t.TempDir()
			fakeGit := filepath.Join(binDir, "git")
			script := `#!/bin/sh
printf '%s' "$GIT_STDERR" >&2
exit 128
`
			if err := os.WriteFile(fakeGit, []byte(script), 0o755); err != nil {
				t.Fatalf("write fake git: %v", err)
			}
			t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
			t.Setenv("GIT_STDERR", stderr)

			client := NewCommandClient(slog.New(slog.NewTextHandler(os.Stderr, nil)))
			ahead, behind, err := client.RevListAheadBehind(t.Context(), "/repo", "origin/main")
			if err != nil {
				t.Fatalf("RevListAheadBehind returned error: %v", err)
			}
			if ahead != 0 || behind != 0 {
				t.Fatalf("ahead/behind = %d/%d, want 0/0", ahead, behind)
			}
		})
	}
}

func TestCommandClient_RevListAheadBehind_UnexpectedErrorsReturnWrappedError(t *testing.T) {
	t.Run("exit 128 unknown stderr", func(t *testing.T) {
		binDir := t.TempDir()
		fakeGit := filepath.Join(binDir, "git")
		script := `#!/bin/sh
printf '%s' 'fatal: some other git failure' >&2
exit 128
`
		if err := os.WriteFile(fakeGit, []byte(script), 0o755); err != nil {
			t.Fatalf("write fake git: %v", err)
		}
		t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

		client := NewCommandClient(slog.New(slog.NewTextHandler(os.Stderr, nil)))
		_, _, err := client.RevListAheadBehind(t.Context(), "/repo", "origin/main")
		if err == nil {
			t.Fatal("RevListAheadBehind error = nil, want error")
		}
		if got := err.Error(); !strings.Contains(got, "rev-list ahead/behind origin/main") {
			t.Fatalf("error = %q, want wrapped message", got)
		}
	})

	t.Run("non-128 code with no-upstream-like stderr", func(t *testing.T) {
		binDir := t.TempDir()
		fakeGit := filepath.Join(binDir, "git")
		script := `#!/bin/sh
printf '%s' 'fatal: no upstream configured' >&2
exit 1
`
		if err := os.WriteFile(fakeGit, []byte(script), 0o755); err != nil {
			t.Fatalf("write fake git: %v", err)
		}
		t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

		client := NewCommandClient(slog.New(slog.NewTextHandler(os.Stderr, nil)))
		_, _, err := client.RevListAheadBehind(t.Context(), "/repo", "origin/main")
		if err == nil {
			t.Fatal("RevListAheadBehind error = nil, want error")
		}
	})
}

func TestCommandClient_ListBranches_PatternMatch_ReturnsShortNames(t *testing.T) {
	binDir := t.TempDir()
	argsFile := filepath.Join(t.TempDir(), "git-args")
	fakeGit := filepath.Join(binDir, "git")
	script := `#!/bin/sh
pat=$6
for b in release/1.0 release/1.1 main; do
  case $b in
    $pat) printf '%s\n' "$b" ;;
  esac
done
printf '%s\n' "$*" >> "$GIT_ARGS_FILE"
exit 0
`
	if err := os.WriteFile(fakeGit, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake git: %v", err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("GIT_ARGS_FILE", argsFile)

	client := NewCommandClient(slog.New(slog.NewTextHandler(os.Stderr, nil)))
	branches, err := client.ListBranches(t.Context(), "/repo", "release/*")
	if err != nil {
		t.Fatalf("ListBranches returned error: %v", err)
	}

	want := []string{"release/1.0", "release/1.1"}
	if !slices.Equal(branches, want) {
		t.Fatalf("ListBranches = %v, want %v", branches, want)
	}

	args, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatalf("read args file: %v", err)
	}
	wantArgs := "-C /repo branch --format=%(refname:short) --list release/*\n"
	if string(args) != wantArgs {
		t.Fatalf("git args = %q, want %q", string(args), wantArgs)
	}
}

func TestCommandClient_ListBranches_EmptyPattern_ReturnsAllLocalBranches(t *testing.T) {
	binDir := t.TempDir()
	argsFile := filepath.Join(t.TempDir(), "git-args")
	fakeGit := filepath.Join(binDir, "git")
	script := `#!/bin/sh
printf 'main\ndevelop\nfeature/ABC-123\n'
printf '%s\n' "$*" >> "$GIT_ARGS_FILE"
exit 0
`
	if err := os.WriteFile(fakeGit, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake git: %v", err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("GIT_ARGS_FILE", argsFile)

	client := NewCommandClient(slog.New(slog.NewTextHandler(os.Stderr, nil)))
	branches, err := client.ListBranches(t.Context(), "/repo", "")
	if err != nil {
		t.Fatalf("ListBranches returned error: %v", err)
	}

	want := []string{"main", "develop", "feature/ABC-123"}
	if !slices.Equal(branches, want) {
		t.Fatalf("ListBranches = %v, want %v", branches, want)
	}

	args, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatalf("read args file: %v", err)
	}
	wantArgs := "-C /repo branch --format=%(refname:short)\n"
	if string(args) != wantArgs {
		t.Fatalf("git args = %q, want %q", string(args), wantArgs)
	}
}

func TestCommandClient_ListBranches_GitError_WrappedWithPattern(t *testing.T) {
	binDir := t.TempDir()
	fakeGit := filepath.Join(binDir, "git")
	script := `#!/bin/sh
printf '%s' 'fatal: not a git repository' >&2
exit 128
`
	if err := os.WriteFile(fakeGit, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake git: %v", err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	client := NewCommandClient(slog.New(slog.NewTextHandler(os.Stderr, nil)))
	_, err := client.ListBranches(t.Context(), "/repo", "release/*")
	if err == nil {
		t.Fatal("ListBranches error = nil, want error")
	}

	if got := err.Error(); !strings.Contains(got, `git branch --list "release/*"`) {
		t.Fatalf("error = %q, want contains %q", got, `git branch --list "release/*"`)
	}

	var execErr *ExecError
	if !errors.As(err, &execErr) {
		t.Fatalf("error = %T, want wrapped *ExecError", err)
	}
	if execErr.ExitCode != 128 {
		t.Fatalf("ExitCode = %d, want 128", execErr.ExitCode)
	}
}
