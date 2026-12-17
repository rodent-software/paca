package gitlfs

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"

	"rodent.software/paca/artifact"
)

// GitOptions configure the Git-backed metadata repository.
type GitOptions struct {
	// Remote is a Git remote URL, for example ssh://git@forge/repo.git or a
	// local path used by tests.
	Remote string
	// Branch is the metadata branch. The default is "paca".
	Branch string
	// Dir is a local working cache owned by Paca.
	Dir string
	// Blobs holds the content-addressed blob layer. Use NewLFSClient for a
	// remote Git LFS repository or a local store in tests.
	Blobs artifact.BlobStore
}

// GitRepository implements Repository over a Git metadata branch and a
// separate blob store. It is the Git metadata transport for the Git LFS store: the
// metadata is ordinary Git files, while blobs are content-addressed elsewhere.
type GitRepository struct {
	remote string
	branch string
	dir    string
	blobs  artifact.BlobStore

	mu sync.Mutex
}

// NewGitRepository validates options and returns a lazy repository. Network
// work happens on the first read or write.
func NewGitRepository(options GitOptions) (*GitRepository, error) {
	if options.Remote == "" {
		return nil, errors.New("git repository needs a remote")
	}
	if options.Dir == "" {
		return nil, errors.New("git repository needs a local directory")
	}
	if options.Blobs == nil {
		return nil, errors.New("git repository needs a blob store")
	}
	branch := options.Branch
	if branch == "" {
		branch = "paca"
	}
	return &GitRepository{
		remote: options.Remote,
		branch: branch,
		dir:    options.Dir,
		blobs:  options.Blobs,
	}, nil
}

var _ Repository = (*GitRepository)(nil)

// Stat delegates to the blob store.
func (g *GitRepository) Stat(ctx context.Context, digest artifact.Digest) (artifact.BlobInfo, error) {
	select {
	case <-ctx.Done():
		return artifact.BlobInfo{}, ctx.Err()
	default:
	}
	return g.blobs.Stat(ctx, digest)
}

// Open delegates to the blob store.
func (g *GitRepository) Open(ctx context.Context, digest artifact.Digest, offset, length int64) (io.ReadCloser, error) {
	return g.blobs.Open(ctx, digest, offset, length)
}

// Put delegates to the blob store.
func (g *GitRepository) Put(ctx context.Context, digest artifact.Digest, size int64, reader io.Reader) (bool, error) {
	return g.blobs.Put(ctx, digest, size, reader)
}

// ReadFile reads a metadata file from the current branch tip.
func (g *GitRepository) ReadFile(ctx context.Context, path string) ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if err := g.syncLocked(ctx); err != nil {
		return nil, err
	}
	if !validPath(path) {
		return nil, fmt.Errorf("invalid metadata path %q", path)
	}
	if err := g.gitOptional(ctx, "cat-file", "-e", g.branch+":"+path); err != nil {
		return nil, artifact.ErrNotFound
	}
	return g.git(ctx, "show", g.branch+":"+path)
}

// WriteFiles applies a metadata commit and pushes it.
func (g *GitRepository) WriteFiles(ctx context.Context, message string, files map[string][]byte, remove []string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if err := g.syncLocked(ctx); err != nil {
		return err
	}
	for _, path := range remove {
		if !validPath(path) {
			return fmt.Errorf("invalid metadata path %q", path)
		}
		if err := os.Remove(filepath.Join(g.dir, filepath.FromSlash(path))); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	for path, data := range files {
		if !validPath(path) {
			return fmt.Errorf("invalid metadata path %q", path)
		}
		target := filepath.Join(g.dir, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(target, data, 0o644); err != nil {
			return err
		}
	}
	if err := g.gitErr(ctx, "add", "-A"); err != nil {
		return err
	}
	status, err := g.git(ctx, "status", "--porcelain")
	if err != nil {
		return err
	}
	if len(strings.TrimSpace(string(status))) == 0 {
		return nil
	}
	if message == "" {
		message = "paca: update metadata"
	}
	if err := g.gitErr(ctx, "-c", "user.name=Paca", "-c", "user.email=paca@localhost", "commit", "-m", message); err != nil {
		return err
	}
	output, err := g.run(ctx, "push", "origin", "HEAD:refs/heads/"+g.branch)
	if err == nil {
		return nil
	}
	if pushConflict(output) {
		return fmt.Errorf("%w: %s", ErrConflict, redactCredentials(strings.TrimSpace(string(output))))
	}
	return fmt.Errorf("git push: %w: %s", err, redactCredentials(strings.TrimSpace(string(output))))
}

func pushConflict(output []byte) bool {
	message := strings.ToLower(string(output))
	return strings.Contains(message, "non-fast-forward") ||
		strings.Contains(message, "fetch first") ||
		strings.Contains(message, "[rejected]")
}

func (g *GitRepository) syncLocked(ctx context.Context) error {
	if err := os.MkdirAll(g.dir, 0o755); err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Join(g.dir, ".git")); errors.Is(err, os.ErrNotExist) {
		if err := g.gitErr(ctx, "init"); err != nil {
			return err
		}
		if err := g.gitErr(ctx, "remote", "add", "origin", g.remote); err != nil {
			return err
		}
	} else if err != nil {
		return err
	} else if err := g.gitErr(ctx, "remote", "set-url", "origin", g.remote); err != nil {
		return err
	}

	hasRemote, err := g.remoteHasBranch(ctx)
	if err != nil {
		return err
	}
	if hasRemote {
		if err := g.gitErr(ctx, "fetch", "--prune", "origin"); err != nil {
			return err
		}
		if err := g.gitErr(ctx, "checkout", "-B", g.branch, "origin/"+g.branch); err != nil {
			return err
		}
		return g.gitErr(ctx, "reset", "--hard", "origin/"+g.branch)
	}

	// The first writer creates the metadata branch. A reader on an empty repo
	// sees no files and reports ErrNotFound from ReadFile.
	if err := g.gitErr(ctx, "checkout", "-B", g.branch); err != nil {
		if err := g.gitErr(ctx, "checkout", "--orphan", g.branch); err != nil {
			return err
		}
		_ = g.gitOptional(ctx, "rm", "-rf", "--ignore-unmatch", ".")
	}
	return nil
}

func (g *GitRepository) remoteHasBranch(ctx context.Context) (bool, error) {
	out, err := g.git(ctx, "ls-remote", "--heads", "origin", "refs/heads/"+g.branch)
	if err != nil {
		return false, err
	}
	return strings.TrimSpace(string(out)) != "", nil
}

func (g *GitRepository) gitErr(ctx context.Context, args ...string) error {
	_, err := g.git(ctx, args...)
	return err
}

func (g *GitRepository) git(ctx context.Context, args ...string) ([]byte, error) {
	output, err := g.run(ctx, args...)
	if err != nil {
		return nil, fmt.Errorf("git %s: %w: %s", redactCredentials(strings.Join(args, " ")), err, redactCredentials(strings.TrimSpace(string(output))))
	}
	return output, nil
}

func (g *GitRepository) gitOptional(ctx context.Context, args ...string) error {
	_, err := g.run(ctx, args...)
	return err
}

func (g *GitRepository) run(ctx context.Context, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", g.dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	output, err := cmd.CombinedOutput()
	if err != nil {
		return output, err
	}
	return output, nil
}

func validPath(path string) bool {
	if path == "" || filepath.IsAbs(path) || strings.Contains(path, "\\") {
		return false
	}
	clean := filepath.ToSlash(filepath.Clean(filepath.FromSlash(path)))
	return clean == path && clean != "." && clean != ".." && !strings.HasPrefix(clean, "../")
}
