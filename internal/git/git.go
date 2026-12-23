package git

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"github.com/D1ssolve/wtui/internal/config"
	"log/slog"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/D1ssolve/wtui/internal/domain"
)

const subprocessTimeout = 30 * time.Second

// RefGuard pins one full local ref to an exact OID so a ref-store
// transaction can verify it atomically alongside another ref update.
type RefGuard struct {
	Ref string
	OID string
}

type Client interface {
	IsValidRepo(ctx context.Context, repoPath string) error

	BaseBranch(ctx context.Context, repoPath string) (string, error)

	BranchExists(ctx context.Context, repoPath, branch string) (bool, error)

	// ListBranches lists local branches under repoPath matching the git glob pattern.
	// Returns short names (no refs/heads/ prefix). Empty pattern omits --list and returns all local branches.
	ListBranches(ctx context.Context, repoPath string, pattern string) ([]string, error)

	RemoteBranchExists(ctx context.Context, repoPath, branch string) (bool, error)
	// ListRemoteBranches lists the configured remote's tracking branches (short
	// names, sorted, without HEAD) as of the last fetch.
	ListRemoteBranches(ctx context.Context, repoPath string) ([]string, error)
	RemoteRefSHA(ctx context.Context, repoPath, ref string) (string, error)
	RemoteRefSHAAt(ctx context.Context, repoPath, capturedRemoteURL, ref string) (string, error)

	ListWorktrees(ctx context.Context, repoPath string) ([]WorktreeEntry, error)

	AddWorktree(ctx context.Context, repoPath, dest, branch string, newBranch bool, base string) error

	AddDetachedWorktree(ctx context.Context, repoPath, dest, ref string) error

	AddWorktreeWithTracking(ctx context.Context, repoPath, dest, localBranch, remoteBranch string) error

	// CreateBranchFromBranch creates a new branch from an existing branch.
	// Command: git -C <repoPath> branch <newBranch> <fromBranch>
	CreateBranchFromBranch(ctx context.Context, repoPath, newBranch, fromBranch string) error

	CommonDir(ctx context.Context, worktreePath string) (string, error)

	GetWorktreeBranch(ctx context.Context, worktreePath string) (string, error)

	RemoveWorktree(ctx context.Context, commonDir, worktreePath string, force bool) error
	MoveWorktree(ctx context.Context, repoPath, worktreePath, destination string) error
	RepairWorktree(ctx context.Context, repoPath, worktreePath string) error

	IsDirty(ctx context.Context, worktreePath string) (bool, error)

	RepoStatus(ctx context.Context, worktreePath string) (RawStatus, error)
	ListLocalFiles(ctx context.Context, repoPath string) ([]string, error)

	OperationState(ctx context.Context, worktreePath string) ([]domain.RepoState, error)

	IsAncestor(ctx context.Context, repoPath, ancestor, descendant string) (bool, error)

	Version(ctx context.Context) (major, minor int, err error)

	RevListCount(ctx context.Context, worktreePath, tip, base string) (int, error)

	ResolveRef(ctx context.Context, repoPath, ref string) (string, error)

	RevListAheadBehind(ctx context.Context, worktreePath, trackingBranch string) (ahead, behind int, err error)

	Fetch(ctx context.Context, worktreePath string) error

	// EnsureCommit guarantees commit sha is readable from repoPath, fetching
	// only that object from the configured remote when missing. No local or remote refs are
	// moved; a fetch failure is returned so callers fail closed.
	EnsureCommit(ctx context.Context, repoPath, sha string) error

	RemoteURL(ctx context.Context, worktreePath, remote string) (string, error)

	// PushURL returns the destination `git push` uses for the remote: the
	// configured pushurl when present, the fetch URL otherwise. Callers that
	// bind proofs to a remote identity must verify this matches RemoteURL
	// before pushing.
	PushURL(ctx context.Context, worktreePath, remote string) (string, error)

	Checkout(ctx context.Context, worktreePath, branch string) error

	Merge(ctx context.Context, worktreePath, branch string) error
	MergeNoFF(ctx context.Context, worktreePath, ref string) error
	MergeFFOnly(ctx context.Context, worktreePath, ref string) error

	// BuildMergeCommit constructs a commit from exact commit SHAs in an
	// isolated detached worktree. Empty method means merge; supported methods
	// are merge, squash, and rebase. No branches or caller checkout are changed.
	BuildMergeCommit(ctx context.Context, repoPath, targetSHA, headSHA, method string) (string, error)

	MergeAbort(ctx context.Context, worktreePath string) error
	// CherryPick applies commit onto HEAD with a "(cherry picked from commit ...)" trailer,
	// using the first parent as mainline for merge commits; a failed pick is aborted.
	CherryPick(ctx context.Context, worktreePath, commit string) error
	// MergeIsNoop reports whether merging branch into base would leave base's tree unchanged,
	// i.e. branch's changes are already in base (for example through a squash merge).
	MergeIsNoop(ctx context.Context, repoPath, base, branch string) (bool, error)
	// MergeConflicts lists the files a merge of ref into base would conflict on, without touching any worktree.
	MergeConflicts(ctx context.Context, repoPath, base, ref string) ([]string, error)
	// CommitsMentioning lists commits reachable from ref whose message contains text.
	CommitsMentioning(ctx context.Context, repoPath, ref, text string) ([]string, error)

	Rebase(ctx context.Context, worktreePath, upstream string) error

	Push(ctx context.Context, worktreePath string, lineCh chan<- string) error

	// PushBranchExplicit pushes a specific branch to the configured remote with upstream tracking.
	// Command: git -C <worktreePath> push -u <remote> <branch>
	PushBranchExplicit(ctx context.Context, worktreePath, branch string) error

	PushRef(ctx context.Context, worktreePath, source, target string) error

	Stash(ctx context.Context, worktreePath string, pop bool, includeUntracked bool) error

	CreateTag(ctx context.Context, repoPath, tag, ref, message string) error
	// TagMessage reads the message of an annotated tag object, signature excluded.
	TagMessage(ctx context.Context, repoPath, tagObjectOID string) (string, error)

	// PushTag publishes tagObjectOID to refs/tags/<tag> on the captured
	// remote URL (never a mutable remote name) without force; a tag that
	// moved after verification is rejected by the remote.
	PushTag(ctx context.Context, worktreePath, capturedRemoteURL, tag, tagObjectOID string) error

	DeleteTag(ctx context.Context, repoPath, tag string) error

	// DeleteTagIfUnchanged deletes refs/tags/<tag> only when it still points at
	// expectedOID, so a concurrent replacement is never removed.
	DeleteTagIfUnchanged(ctx context.Context, repoPath, tag, expectedOID string) error

	ListTags(ctx context.Context, repoPath string) ([]domain.TagInfo, error)

	TagExists(ctx context.Context, repoPath, tag string) (bool, error)

	LatestSemverTag(ctx context.Context, repoPath, branch string) (string, error)
	// CommitLog lists commits reachable from to but not from (all of to when from is empty), newest first.
	CommitLog(ctx context.Context, repoPath, from, to string) ([]domain.Commit, error)

	DeleteBranch(ctx context.Context, repoPath, branch string) error
	VerifyLocalRefGuards(ctx context.Context, repoPath string, guards []RefGuard) error
	// DeleteBranchIfUnchanged deletes refs/heads/<branch> only when it still
	// points at expectedSHA. When guards is non-empty, every guard ref is
	// verified against its exact OID in the same update-ref --stdin
	// transaction as the source deletion, so a target identity change aborts
	// the delete atomically. Guard refs must be full refs in the same local
	// ref store as the source branch; symbolic refs are rejected.
	DeleteBranchIfUnchanged(ctx context.Context, repoPath, branch, expectedSHA string, guards ...RefGuard) error

	// DeleteRemoteRefIfUnchanged deletes a full branch or tag ref on the
	// captured remote URL only when it still points at the exact expectedOID.
	// expectedOID must be nonempty; annotated tags require their tag object OID.
	DeleteRemoteRefIfUnchanged(ctx context.Context, repoPath, capturedRemoteURL, ref, expectedOID string) error

	// PushRefWithLease pushes exactOID to the full remote targetRef on the
	// captured remote URL (never a mutable remote name) only when the lease
	// holds: an empty leaseOID requires leaseRef to be absent, a non-empty
	// leaseOID requires leaseRef to point at it exactly. A failed lease
	// fails the whole push, so a conflicting or moved target is never
	// overwritten.
	PushRefWithLease(ctx context.Context, repoPath, capturedRemoteURL, targetRef, exactOID, leaseRef, leaseOID string) error
}

type CommandClient struct {
	remote config.RemoteName
	logger *slog.Logger
}

var _ Client = (*CommandClient)(nil)

func NewCommandClient(logger *slog.Logger) *CommandClient {
	return NewRemoteCommandClient(logger, config.RemoteName{})
}

func NewRemoteCommandClient(logger *slog.Logger, remote config.RemoteName) *CommandClient {
	return &CommandClient{logger: logger, remote: remote}
}

func (c *CommandClient) execGit(ctx context.Context, args ...string) (string, error) {
	out, err := c.execGitRaw(ctx, args...)
	return strings.TrimRight(out, "\n"), err
}

func (c *CommandClient) execGitRaw(ctx context.Context, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, subprocessTimeout)
	defer cancel()

	argv := append([]string{"git"}, args...)

	c.logger.InfoContext(ctx, "exec git", slog.Any("argv", argv))

	cmd := exec.CommandContext(ctx, "git", args...)
	if ctx.Value(noLazyFetchKey{}) != nil {
		cmd.Env = append(cmd.Environ(), "GIT_NO_LAZY_FETCH=1")
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		exitCode := 1
		if exitErr, ok := err.(*exec.ExitError); ok {
			exitCode = exitErr.ExitCode()
		}
		return "", &ExecError{
			Argv:     argv,
			ExitCode: exitCode,
			Stderr:   stderr.String(),
		}
	}

	return stdout.String(), nil
}

func (c *CommandClient) IsValidRepo(ctx context.Context, repoPath string) error {
	_, err := c.execGit(ctx, "-C", repoPath, "rev-parse", "--is-inside-work-tree")
	return err
}

func (c *CommandClient) BaseBranch(ctx context.Context, repoPath string) (string, error) {
	remotePrefix := c.remote.Tracking("")
	head := remotePrefix + "HEAD"
	_, err := c.execGit(ctx, "-C", repoPath, "show-ref", "--verify", "--quiet", head)
	if err == nil {
		out, symErr := c.execGit(ctx, "-C", repoPath, "symbolic-ref", head)
		if symErr != nil {
			return "", fmt.Errorf("git symbolic-ref %s: %w", head, symErr)
		}

		if after, ok := strings.CutPrefix(out, remotePrefix); ok {
			return after, nil
		}
		return out, nil
	}

	out, err := c.execGit(ctx, "-C", repoPath, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return "", fmt.Errorf("git rev-parse --abbrev-ref HEAD: %w", err)
	}
	return out, nil
}

func (c *CommandClient) BranchExists(ctx context.Context, repoPath, branch string) (bool, error) {
	_, err := c.execGit(ctx, "-C", repoPath, "show-ref", "--verify", "--quiet", "refs/heads/"+branch)
	if err == nil {
		return true, nil
	}

	var execErr *ExecError
	if errors.As(err, &execErr) && execErr.ExitCode == 1 {
		return false, nil
	}
	return false, err
}

func (c *CommandClient) ListBranches(ctx context.Context, repoPath, pattern string) ([]string, error) {
	args := []string{"-C", repoPath, "branch", "--format=%(refname:short)"}
	if pattern != "" {
		args = append(args, "--list", pattern)
	}
	out, err := c.execGit(ctx, args...)
	if err != nil {
		if pattern == "" {
			return nil, fmt.Errorf("git branch --format=%%(refname:short): %w", err)
		}
		return nil, fmt.Errorf("git branch --list %q: %w", pattern, err)
	}

	lines := strings.Split(out, "\n")
	branches := make([]string, 0, len(lines))
	for _, line := range lines {
		branch := strings.TrimSpace(line)
		if branch == "" {
			continue
		}
		branches = append(branches, branch)
	}
	return branches, nil
}

func (c *CommandClient) RemoteBranchExists(ctx context.Context, repoPath, branch string) (bool, error) {
	if err := c.requireRemote(ctx, repoPath); err != nil {
		return false, err
	}
	// ls-remote patterns match any ref ending in the pattern (and globs), so
	// only a returned refname equal to the full branch ref proves existence.
	ref := "refs/heads/" + branch
	out, err := c.execGit(ctx, "-C", repoPath, "ls-remote", "--exit-code", "--heads", c.remote.String(), ref)
	var execErr *ExecError
	if errors.As(err, &execErr) && execErr.ExitCode == 2 {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	for line := range strings.SplitSeq(out, "\n") {
		if _, name, ok := strings.Cut(strings.TrimSpace(line), "\t"); ok && name == ref {
			return true, nil
		}
	}
	return false, nil
}

func (c *CommandClient) ListRemoteBranches(ctx context.Context, repoPath string) ([]string, error) {
	if err := c.requireRemote(ctx, repoPath); err != nil {
		return nil, err
	}
	// Full refnames: %(refname:short) shortens <remote>/HEAD to the bare remote name.
	prefix := c.remote.Tracking("")
	out, err := c.execGit(ctx, "-C", repoPath, "for-each-ref", "--format=%(refname)", prefix)
	if err != nil {
		return nil, err
	}
	var branches []string
	for line := range strings.SplitSeq(out, "\n") {
		if branch, ok := strings.CutPrefix(strings.TrimSpace(line), prefix); ok && branch != "" && branch != "HEAD" {
			branches = append(branches, branch)
		}
	}
	slices.Sort(branches)
	return branches, nil
}

func (c *CommandClient) RemoteRefSHA(ctx context.Context, repoPath, ref string) (string, error) {
	if err := c.requireRemote(ctx, repoPath); err != nil {
		return "", err
	}
	if !validRemoteRef(ref) {
		return "", fmt.Errorf("invalid full remote ref %q", ref)
	}
	remote := c.remote.String()
	return readRemoteRef(ctx, "remote\x00"+repoPath+"\x00"+remote, ref, func(flags []string, patterns ...string) (string, error) {
		args := append(append([]string{"-C", repoPath, "ls-remote"}, flags...), remote)
		return c.execGit(ctx, append(args, patterns...)...)
	})
}

func parseRemoteRefSHA(out, ref string) (string, error) {
	sha, found, err := findRemoteRef(out, ref)
	if err != nil || found || strings.TrimSpace(out) == "" {
		return sha, err
	}
	return "", fmt.Errorf("ls-remote returned no exact match for %s", ref)
}

func findRemoteRef(out, ref string) (string, bool, error) {
	for line := range strings.SplitSeq(out, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 2 && fields[1] == ref {
			if !validObjectID(fields[0]) {
				return "", true, fmt.Errorf("ls-remote returned invalid OID for %s", ref)
			}
			return fields[0], true, nil
		}
	}
	return "", false, nil
}

func validRemoteRef(ref string) bool {
	base := strings.TrimSuffix(ref, "^{}")
	return (strings.HasPrefix(base, "refs/heads/") || strings.HasPrefix(base, "refs/tags/")) &&
		len(base) > len("refs/tags/") && !strings.ContainsAny(base, " ~^:?*[\\") && !strings.Contains(base, "..")
}

func (c *CommandClient) ListWorktrees(ctx context.Context, repoPath string) ([]WorktreeEntry, error) {
	out, err := c.execGit(ctx, "-C", repoPath, "worktree", "list", "--porcelain")
	if err != nil {
		return nil, err
	}
	return parseWorktreeListPorcelain(out), nil
}

func (c *CommandClient) AddWorktree(ctx context.Context, repoPath, dest, branch string, newBranch bool, base string) error {
	var args []string
	if newBranch {
		args = []string{"-C", repoPath, "worktree", "add", "-b", branch, dest, base}
	} else {
		args = []string{"-C", repoPath, "worktree", "add", dest, branch}
	}
	_, err := c.execGit(ctx, args...)
	return err
}

func (c *CommandClient) AddDetachedWorktree(ctx context.Context, repoPath, dest, ref string) error {
	_, err := c.execGit(ctx, "-C", repoPath, "worktree", "add", "--detach", dest, ref)
	return err
}

func (c *CommandClient) AddWorktreeWithTracking(ctx context.Context, repoPath, dest, localBranch, remoteBranch string) error {
	if err := c.Fetch(ctx, repoPath); err != nil {
		return err
	}
	args := []string{"-C", repoPath, "worktree", "add", "--track", "-b", localBranch, dest, c.remote.Tracking(remoteBranch)}
	_, err := c.execGit(ctx, args...)
	return err
}

func (c *CommandClient) CreateBranchFromBranch(ctx context.Context, repoPath, newBranch, fromBranch string) error {
	_, err := c.execGit(ctx, "-C", repoPath, "branch", newBranch, fromBranch)
	return err
}

func (c *CommandClient) CommonDir(ctx context.Context, worktreePath string) (string, error) {
	out, err := c.execGit(ctx, "-C", worktreePath, "rev-parse", "--git-common-dir")
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(out) {
		out = filepath.Join(worktreePath, out)
	}
	return out, nil
}

func (c *CommandClient) GetWorktreeBranch(ctx context.Context, worktreePath string) (string, error) {
	out, err := c.execGit(ctx, "-C", worktreePath, "branch", "--show-current")
	if err != nil {
		return "", err
	}

	return out, nil
}

func (c *CommandClient) RemoveWorktree(ctx context.Context, commonDir, worktreePath string, force bool) error {
	args := []string{"--git-dir=" + commonDir, "worktree", "remove"}
	if force {
		args = append(args, "--force")
	}
	args = append(args, worktreePath)
	_, err := c.execGit(ctx, args...)
	return err
}

func (c *CommandClient) MoveWorktree(ctx context.Context, repoPath, worktreePath, destination string) error {
	_, err := c.execGit(ctx, "-C", repoPath, "worktree", "move", worktreePath, destination)
	return err
}

func (c *CommandClient) RepairWorktree(ctx context.Context, repoPath, worktreePath string) error {
	_, err := c.execGit(ctx, "-C", repoPath, "worktree", "repair", worktreePath)
	return err
}

func (c *CommandClient) IsDirty(ctx context.Context, worktreePath string) (bool, error) {
	out, err := c.execGit(ctx, "-C", worktreePath, "status", "--porcelain")
	if err != nil {
		return false, err
	}
	return strings.TrimSpace(out) != "", nil
}

func (c *CommandClient) Version(ctx context.Context) (major, minor int, err error) {
	out, err := c.execGit(ctx, "--version")
	if err != nil {
		return 0, 0, err
	}

	const prefix = "git version "
	if !strings.HasPrefix(out, prefix) {
		return 0, 0, fmt.Errorf("unexpected git version output: %q", out)
	}

	versionStr := strings.TrimPrefix(out, prefix)
	versionStr = strings.Fields(versionStr)[0]
	parts := strings.SplitN(versionStr, ".", 3)
	if len(parts) < 2 {
		return 0, 0, fmt.Errorf("cannot parse git version from %q", out)
	}

	major, err = strconv.Atoi(parts[0])
	if err != nil {
		return 0, 0, fmt.Errorf("cannot parse major version from %q: %w", out, err)
	}
	minor, err = strconv.Atoi(parts[1])
	if err != nil {
		return 0, 0, fmt.Errorf("cannot parse minor version from %q: %w", out, err)
	}

	return major, minor, nil
}

func (c *CommandClient) RevListCount(ctx context.Context, worktreePath, tip, base string) (int, error) {
	out, err := c.execGit(ctx, "-C", worktreePath, "rev-list", "--count", tip+"..."+base)
	if err != nil {

		var execErr *ExecError
		if errors.As(err, &execErr) {
			return 0, nil
		}
		return 0, fmt.Errorf("rev-list count %s...%s: %w", tip, base, err)
	}
	n, parseErr := strconv.Atoi(strings.TrimSpace(out))
	if parseErr != nil {
		return 0, fmt.Errorf("rev-list count: unexpected output %q: %w", out, parseErr)
	}
	return n, nil
}

func (c *CommandClient) ResolveRef(ctx context.Context, repoPath, ref string) (string, error) {
	out, err := c.execGit(ctx, "-C", repoPath, "rev-parse", ref)
	if err != nil {
		return "", err
	}

	sha := strings.TrimSpace(out)
	if sha == "" {
		return "", fmt.Errorf("resolve ref %s: empty output", ref)
	}

	return sha, nil
}

func (c *CommandClient) RevListAheadBehind(ctx context.Context, worktreePath, trackingBranch string) (ahead, behind int, err error) {
	out, runErr := c.execGit(ctx, "-C", worktreePath, "rev-list", "--count", "--left-right",
		"HEAD..."+trackingBranch)
	if runErr != nil {
		var execErr *ExecError
		if errors.As(runErr, &execErr) {
			if execErr.ExitCode == 128 {
				stderrLower := strings.ToLower(execErr.Stderr)
				if strings.Contains(stderrLower, "no upstream") ||
					strings.Contains(stderrLower, "unknown revision") ||
					strings.Contains(stderrLower, "does not exist") ||
					strings.Contains(stderrLower, "bad revision") {
					return 0, 0, nil
				}
			}
		}
		return 0, 0, fmt.Errorf("rev-list ahead/behind %s: %w", trackingBranch, runErr)
	}

	parts := strings.SplitN(strings.TrimSpace(out), "\t", 2)
	if len(parts) != 2 {
		return 0, 0, fmt.Errorf("rev-list ahead/behind: unexpected output %q", out)
	}
	a, err := strconv.Atoi(parts[0])
	if err != nil {
		return 0, 0, fmt.Errorf("rev-list ahead/behind: parse ahead %q: %w", parts[0], err)
	}
	b, err := strconv.Atoi(parts[1])
	if err != nil {
		return 0, 0, fmt.Errorf("rev-list ahead/behind: parse behind %q: %w", parts[1], err)
	}
	return a, b, nil
}

func (c *CommandClient) Fetch(ctx context.Context, worktreePath string) error {
	if err := c.requireRemote(ctx, worktreePath); err != nil {
		return err
	}
	_, err := c.execGit(ctx, "-C", worktreePath, "fetch", c.remote.String())
	return err
}

func (c *CommandClient) Checkout(ctx context.Context, worktreePath, branch string) error {
	_, err := c.execGit(ctx, "-C", worktreePath, "checkout", branch)
	return err
}

func (c *CommandClient) Merge(ctx context.Context, worktreePath, branch string) error {
	_, err := c.execGit(ctx, "-C", worktreePath, "merge", branch)
	return err
}

func (c *CommandClient) MergeNoFF(ctx context.Context, worktreePath, ref string) error {
	_, err := c.execGit(ctx, "-C", worktreePath, "merge", "--no-ff", "--no-edit", ref)
	return err
}

func (c *CommandClient) MergeFFOnly(ctx context.Context, worktreePath, ref string) error {
	_, err := c.execGit(ctx, "-C", worktreePath, "merge", "--ff-only", ref)
	return err
}

func (c *CommandClient) MergeAbort(ctx context.Context, worktreePath string) error {
	_, err := c.execGit(ctx, "-C", worktreePath, "merge", "--abort")
	return err
}

// ErrCherryPickEmpty reports a pick whose changes the target already has.
var ErrCherryPickEmpty = errors.New("cherry-pick: changes already present")

func (c *CommandClient) CherryPick(ctx context.Context, worktreePath, commit string) error {
	parents, err := c.execGit(ctx, "-C", worktreePath, "rev-list", "--parents", "-n", "1", commit)
	if err != nil {
		return err
	}
	args := []string{"-C", worktreePath, "cherry-pick", "-x"}
	if len(strings.Fields(parents)) > 2 {
		args = append(args, "-m", "1")
	}
	if _, err := c.execGit(ctx, append(args, commit)...); err != nil {
		if _, abortErr := c.execGit(ctx, "-C", worktreePath, "cherry-pick", "--abort"); abortErr != nil {
			return errors.Join(err, fmt.Errorf("cherry-pick --abort: %w", abortErr))
		}
		var execErr *ExecError
		if errors.As(err, &execErr) && strings.Contains(execErr.Stderr, "is now empty") {
			return ErrCherryPickEmpty
		}
		return err
	}
	return nil
}

func (c *CommandClient) MergeIsNoop(ctx context.Context, repoPath, base, branch string) (bool, error) {
	out, err := c.execGit(ctx, "-C", repoPath, "merge-tree", "--write-tree", base, branch)
	if err != nil {
		var execErr *ExecError
		if errors.As(err, &execErr) && execErr.ExitCode == 1 {
			return false, nil // conflicts: the branch is not contained
		}
		return false, err
	}
	baseTree, err := c.execGit(ctx, "-C", repoPath, "rev-parse", base+"^{tree}")
	if err != nil {
		return false, err
	}
	merged := strings.Fields(out)
	return len(merged) > 0 && merged[0] == strings.TrimSpace(baseTree), nil
}

// MergeConflicts runs git directly because execGit drops stdout on a non-zero exit,
// and merge-tree reports conflicts as exit 1 with the paths on stdout.
func (c *CommandClient) MergeConflicts(ctx context.Context, repoPath, base, ref string) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, subprocessTimeout)
	defer cancel()
	args := []string{"-C", repoPath, "merge-tree", "--write-tree", "--name-only", "--no-messages", base, ref}
	argv := append([]string{"git"}, args...)
	c.logger.InfoContext(ctx, "exec git", slog.Any("argv", argv))
	cmd := exec.CommandContext(ctx, "git", args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if err == nil {
		return nil, nil
	}
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		return nil, &ExecError{Argv: argv, ExitCode: -1, Stderr: stderr.String() + err.Error()}
	}
	if exitErr.ExitCode() != 1 {
		return nil, &ExecError{Argv: argv, ExitCode: exitErr.ExitCode(), Stderr: stderr.String()}
	}
	// The first line is the merged tree, the rest are the conflicted paths.
	lines := strings.Split(strings.TrimSpace(stdout.String()), "\n")
	return lines[1:], nil
}

func (c *CommandClient) CommitsMentioning(ctx context.Context, repoPath, ref, text string) ([]string, error) {
	out, err := c.execGit(ctx, "-C", repoPath, "log", "--format=%H", "--fixed-strings", "--grep="+text, ref)
	if err != nil {
		return nil, err
	}
	return strings.Fields(out), nil
}

func (c *CommandClient) Rebase(ctx context.Context, worktreePath, upstream string) error {
	_, err := c.execGit(ctx, "-C", worktreePath, "rebase", upstream)
	return err
}

func (c *CommandClient) Push(ctx context.Context, worktreePath string, lineCh chan<- string) error {
	if err := c.requireRemote(ctx, worktreePath); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, subprocessTimeout)
	defer cancel()

	args := []string{"-C", worktreePath, "push", "-u", c.remote.String(), "HEAD"}
	argv := append([]string{"git"}, args...)

	c.logger.InfoContext(ctx, "exec git", slog.Any("argv", argv))

	cmd := exec.CommandContext(ctx, "git", args...)

	var stdoutBuf bytes.Buffer
	cmd.Stdout = &stdoutBuf

	stderrPipe, err := cmd.StderrPipe()
	if err != nil {
		return fmt.Errorf("push: stderr pipe: %w", err)
	}

	if err := cmd.Start(); err != nil {
		return fmt.Errorf("push: start: %w", err)
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		scanner := bufio.NewScanner(stderrPipe)
		for scanner.Scan() {
			line := scanner.Text()
			select {
			case lineCh <- line:
			case <-ctx.Done():

				for scanner.Scan() {
				}
				return
			}
		}
	}()

	runErr := cmd.Wait()
	<-done

	if out := strings.TrimSpace(stdoutBuf.String()); out != "" {
		for line := range strings.SplitSeq(out, "\n") {
			select {
			case lineCh <- line:
			default:

			}
		}
	}

	if runErr != nil {
		exitCode := 1
		if exitErr, ok := runErr.(*exec.ExitError); ok {
			exitCode = exitErr.ExitCode()
		}
		return &ExecError{
			Argv:     argv,
			ExitCode: exitCode,
			Stderr:   "",
		}
	}
	return nil
}

func (c *CommandClient) PushBranchExplicit(ctx context.Context, worktreePath, branch string) error {
	if err := c.requireRemote(ctx, worktreePath); err != nil {
		return err
	}
	_, err := c.execGit(ctx, "-C", worktreePath, "push", "-u", c.remote.String(), branch)
	return err
}

func (c *CommandClient) PushRef(ctx context.Context, worktreePath, source, target string) error {
	if err := c.requireRemote(ctx, worktreePath); err != nil {
		return err
	}
	_, err := c.execGit(ctx, "-C", worktreePath, "push", c.remote.String(), source+":"+target)
	return err
}

func (c *CommandClient) Stash(ctx context.Context, worktreePath string, pop bool, includeUntracked bool) error {
	args := []string{"-C", worktreePath, "stash"}
	if pop {
		args = append(args, "pop")
	} else {
		if includeUntracked {
			args = append(args, "--include-untracked")
		}
	}
	_, err := c.execGit(ctx, args...)
	return err
}

func (c *CommandClient) DeleteBranch(ctx context.Context, repoPath, branch string) error {
	_, err := c.execGit(ctx, "-C", repoPath, "branch", "-d", branch)
	return err
}

func (c *CommandClient) DeleteBranchIfUnchanged(ctx context.Context, repoPath, branch, expectedSHA string, guards ...RefGuard) error {
	ref, err := branchRef(branch)
	if err != nil {
		return err
	}
	if !validObjectID(expectedSHA) {
		return fmt.Errorf("invalid expected SHA %q", expectedSHA)
	}
	if len(guards) == 0 {
		_, err = c.execGit(ctx, "-C", repoPath, "update-ref", "--no-deref", "-d", ref, expectedSHA)
		return err
	}
	if err := c.rejectSymbolicGuardRefs(ctx, repoPath, guards); err != nil {
		return err
	}
	script := guardedDeleteScript(ref, expectedSHA, guards)
	return c.execGitStdin(ctx, repoPath, script, "update-ref", "--stdin")
}

func guardedDeleteScript(sourceRef, expectedSHA string, guards []RefGuard) string {
	var b strings.Builder
	for _, g := range guards {
		fmt.Fprintf(&b, "verify %s %s\n", g.Ref, g.OID)
	}
	fmt.Fprintf(&b, "delete %s %s\n", sourceRef, expectedSHA)
	return b.String()
}

func (c *CommandClient) rejectSymbolicGuardRefs(ctx context.Context, repoPath string, guards []RefGuard) error {
	for _, g := range guards {
		if !validFullRef(g.Ref) {
			return fmt.Errorf("invalid guard ref %q", g.Ref)
		}
		if !validObjectID(g.OID) {
			return fmt.Errorf("invalid guard OID %q", g.OID)
		}
		if _, err := c.execGit(ctx, "-C", repoPath, "symbolic-ref", "-q", g.Ref); err == nil {
			return fmt.Errorf("guard ref %s is symbolic", g.Ref)
		}
	}
	return nil
}

func (c *CommandClient) execGitStdin(ctx context.Context, repoPath, stdin string, args ...string) error {
	ctx, cancel := context.WithTimeout(ctx, subprocessTimeout)
	defer cancel()

	full := append([]string{"-C", repoPath}, args...)
	argv := append([]string{"git"}, full...)

	c.logger.InfoContext(ctx, "exec git", slog.Any("argv", argv))

	cmd := exec.CommandContext(ctx, "git", full...)
	cmd.Stdin = strings.NewReader(stdin)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		exitCode := 1
		if exitErr, ok := err.(*exec.ExitError); ok {
			exitCode = exitErr.ExitCode()
		}
		return &ExecError{Argv: argv, ExitCode: exitCode, Stderr: stderr.String()}
	}
	return nil
}

func (c *CommandClient) PushRefWithLease(ctx context.Context, repoPath, capturedRemoteURL, targetRef, exactOID, leaseRef, leaseOID string) error {
	if !validPushRemoteURL(capturedRemoteURL) {
		return fmt.Errorf("invalid push remote URL %q", capturedRemoteURL)
	}
	if !validRemoteRef(targetRef) {
		return fmt.Errorf("invalid target ref %q", targetRef)
	}
	if !validFullRef(leaseRef) {
		return fmt.Errorf("invalid lease ref %q", leaseRef)
	}
	if !validObjectID(exactOID) {
		return fmt.Errorf("invalid OID %q", exactOID)
	}
	if leaseOID != "" && !validObjectID(leaseOID) {
		return fmt.Errorf("invalid lease OID %q", leaseOID)
	}
	args, operand := pinnedRemoteArgs(repoPath, capturedRemoteURL)
	_, err := c.execGit(ctx, append(args, "push",
		"--force-with-lease="+leaseRef+":"+leaseOID,
		"--", operand, exactOID+":"+targetRef)...)
	return err
}

func branchRef(branch string) (string, error) {
	ref := "refs/heads/" + branch
	if branch == "" || strings.HasPrefix(branch, "refs/") || !validRemoteRef(ref) {
		return "", fmt.Errorf("invalid branch %q", branch)
	}
	return ref, nil
}

func validFullRef(ref string) bool {
	if !strings.HasPrefix(ref, "refs/") || strings.HasSuffix(ref, "/") {
		return false
	}
	if strings.Contains(ref, "..") || strings.Contains(ref, "@{") || strings.ContainsAny(ref, " ~^:?*[\\") {
		return false
	}
	for _, seg := range strings.Split(ref, "/") {
		if seg == "" || strings.HasPrefix(seg, ".") || strings.HasSuffix(seg, ".") || strings.HasPrefix(seg, "-") {
			return false
		}
		for _, ch := range seg {
			if ch < 0x20 || ch == 0x7f {
				return false
			}
		}
	}
	return true
}

func validObjectID(sha string) bool {
	if len(sha) != 40 && len(sha) != 64 {
		return false
	}
	for _, ch := range sha {
		if !strings.ContainsRune("0123456789abcdefABCDEF", ch) {
			return false
		}
	}
	return true
}
