package githost

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"regexp"

	"github.com/google/go-github/v93/github"
	"golang.org/x/crypto/nacl/box"
)

// ErrConflict is a write GitHub refused because the file changed since it
// was read: someone else's change is never overwritten.
var ErrConflict = errors.New("githost: conflict")

// stale is how GitHub says a contents write carried an old blob SHA.
var stale = regexp.MustCompile(`does not match|"sha" wasn't supplied`)

// Content is one file at one ref, with its blob SHA.
type Content struct {
	Path, Content, SHA string
}

// Writer is the write side of a Git host: the commits, branches, pull
// requests, secrets and workflow runs Meridian asks for. GitHub implements it.
type Writer interface {
	File(ctx context.Context, repo Repo, path, ref string) (*Content, error) // ErrNotFound: no such file
	WriteFile(ctx context.Context, repo Repo, path, content, message, sha, branch string) (string, error)
	ParentSHA(ctx context.Context, repo Repo, sha string) (string, error)
	CreateBranch(ctx context.Context, repo Repo, name, from string) error
	CreatePullRequest(ctx context.Context, repo Repo, head, title, body string) (int, string, error)
	PutSecret(ctx context.Context, repo Repo, name, value string) error
	DispatchWorkflow(ctx context.Context, repo Repo, workflow string, inputs map[string]any) error
}

var _ Writer = (*GitHub)(nil)

// writeFail is fail, with GitHub's "the file changed" answers as ErrConflict.
func writeFail(ctx context.Context, resp *github.Response, err error) error {
	out := fail(ctx, resp, err)
	var e *Error
	if errors.As(out, &e) && resp != nil && (resp.StatusCode == http.StatusConflict || resp.StatusCode == http.StatusUnprocessableEntity) && stale.MatchString(e.Message) {
		e.Kind = ErrConflict
	}
	return out
}

// File reads one file with the contents API.
func (g *GitHub) File(ctx context.Context, repo Repo, path, ref string) (*Content, error) {
	cctx, c, owner, name, err := g.start(ctx, repo)
	if err != nil {
		return nil, err
	}
	if ref == "" {
		ref = repo.Branch
	}
	file, _, resp, err := c.Repositories.GetContents(cctx, owner, name, path, &github.RepositoryContentGetOptions{Ref: ref})
	if err != nil {
		return nil, fail(ctx, resp, err)
	}
	if file == nil {
		return nil, &Error{Message: path + " is a directory, not a file", Kind: ErrNotFound}
	}
	text, err := file.GetContent()
	if err != nil {
		return nil, &Error{Message: fmt.Sprintf("GitHub sent %s in a form Meridian doesn't read: %v", path, err)}
	}
	return &Content{Path: path, Content: text, SHA: file.GetSHA()}, nil
}

// WriteFile writes one file with the contents API and returns the commit's
// SHA. Passing the blob SHA that was read makes a stale write fail with
// ErrConflict instead of overwriting someone else's change; "" creates it.
func (g *GitHub) WriteFile(ctx context.Context, repo Repo, path, content, message, sha, branch string) (string, error) {
	cctx, c, owner, name, err := g.start(ctx, repo)
	if err != nil {
		return "", err
	}
	if branch == "" {
		branch = repo.Branch
	}
	opts := &github.RepositoryContentFileOptions{Message: &message, Content: []byte(content), Branch: &branch}
	if sha != "" {
		opts.SHA = &sha
	}
	answer, resp, err := c.Repositories.CreateFile(cctx, owner, name, path, opts)
	if err != nil {
		return "", writeFail(ctx, resp, err)
	}
	return answer.Commit.GetSHA(), nil
}

// ParentSHA is a commit's first parent, "" for a root commit.
func (g *GitHub) ParentSHA(ctx context.Context, repo Repo, sha string) (string, error) {
	cctx, c, owner, name, err := g.start(ctx, repo)
	if err != nil {
		return "", err
	}
	commit, resp, err := c.Repositories.GetCommit(cctx, owner, name, sha, nil)
	if err != nil {
		return "", fail(ctx, resp, err)
	}
	if len(commit.Parents) == 0 {
		return "", nil
	}
	return commit.Parents[0].GetSHA(), nil
}

// CreateBranch makes refs/heads/name at commit from.
func (g *GitHub) CreateBranch(ctx context.Context, repo Repo, branch, from string) error {
	cctx, c, owner, name, err := g.start(ctx, repo)
	if err != nil {
		return err
	}
	_, resp, err := c.Git.CreateRef(cctx, owner, name, github.CreateRef{Ref: "refs/heads/" + branch, SHA: from})
	if err != nil {
		return writeFail(ctx, resp, err)
	}
	return nil
}

// CreatePullRequest opens head against the repository's branch and returns
// its number and its page.
func (g *GitHub) CreatePullRequest(ctx context.Context, repo Repo, head, title, body string) (int, string, error) {
	cctx, c, owner, name, err := g.start(ctx, repo)
	if err != nil {
		return 0, "", err
	}
	pull, resp, err := c.PullRequests.Create(cctx, owner, name, github.CreatePullRequest{Title: &title, Head: head, Base: repo.Branch, Body: &body})
	if err != nil {
		return 0, "", writeFail(ctx, resp, err)
	}
	return pull.GetNumber(), pull.GetHTMLURL(), nil
}

// PutSecret seals value with the repository's public key and stores it as
// an Actions secret. The plaintext never leaves this method.
func (g *GitHub) PutSecret(ctx context.Context, repo Repo, secret, value string) error {
	cctx, c, owner, name, err := g.start(ctx, repo)
	if err != nil {
		return err
	}
	key, resp, err := c.Actions.GetRepoPublicKey(cctx, owner, name)
	if err != nil {
		return fail(ctx, resp, err)
	}
	raw, err := base64.StdEncoding.DecodeString(key.GetKey())
	if err != nil || len(raw) != 32 {
		return &Error{Message: "GitHub sent a repository key Meridian can't read"}
	}
	var public [32]byte
	copy(public[:], raw)
	sealed, err := box.SealAnonymous(nil, []byte(value), &public, rand.Reader)
	if err != nil {
		return &Error{Message: "couldn't seal the secret: " + err.Error()}
	}
	resp, err = c.Actions.CreateOrUpdateRepoSecret(cctx, owner, name, secret, github.SecretRequest{
		KeyID: key.GetKeyID(), EncryptedValue: base64.StdEncoding.EncodeToString(sealed),
	})
	if err != nil {
		return fail(ctx, resp, err)
	}
	return nil
}

// DispatchWorkflow runs workflow on the repository's branch with inputs. A
// workflow that isn't there is ErrNotFound with a message that says what to do.
func (g *GitHub) DispatchWorkflow(ctx context.Context, repo Repo, workflow string, inputs map[string]any) error {
	cctx, c, owner, name, err := g.start(ctx, repo)
	if err != nil {
		return err
	}
	_, resp, err := c.Actions.CreateWorkflowDispatchEventByFileName(cctx, owner, name, workflow, github.CreateWorkflowDispatchEventRequest{Ref: repo.Branch, Inputs: inputs})
	if err != nil {
		out := fail(ctx, resp, err)
		if errors.Is(out, ErrNotFound) {
			return &Error{Message: fmt.Sprintf("%s has no %s workflow on %s: add the CI workflow first", repo.FullName, workflow, repo.Branch), Kind: ErrNotFound}
		}
		return out
	}
	return nil
}
