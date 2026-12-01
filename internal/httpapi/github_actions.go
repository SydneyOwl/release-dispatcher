package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/SydneyOwl/release-dispatcher/internal/store"
)

const (
	githubCacheTTL  = 25 * time.Second
	githubCacheSize = 128
)

var (
	githubRepoPattern     = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,37}[A-Za-z0-9])?/[A-Za-z0-9_.-]{1,100}$`)
	githubWorkflowPattern = regexp.MustCompile(`^(?:[1-9][0-9]{0,18}|[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}\.ya?ml)$`)
	githubTagPattern      = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_./-]{0,79}$`)
	githubTokenPattern    = regexp.MustCompile(`^[A-Za-z0-9_]{1,255}$`)
	githubRunIDPattern    = regexp.MustCompile(`^[1-9][0-9]{0,18}$`)
	githubSHA40Pattern    = regexp.MustCompile(`^[0-9a-f]{40}$`)
)

type githubRun struct {
	ID         string    `json:"id"`
	Attempt    int       `json:"runAttempt"`
	Number     int       `json:"runNumber"`
	Ref        string    `json:"ref"`
	Status     string    `json:"status"`
	Conclusion string    `json:"conclusion"`
	Created    time.Time `json:"createdAt"`
	Linked     bool      `json:"linked,omitempty"`
}

type githubAPIRun struct {
	ID         json.Number `json:"id"`
	Attempt    int         `json:"run_attempt"`
	Number     int         `json:"run_number"`
	Ref        string      `json:"head_branch"`
	Event      string      `json:"event"`
	Status     string      `json:"status"`
	Conclusion string      `json:"conclusion"`
	Created    time.Time   `json:"created_at"`
}

func (v githubAPIRun) view() githubRun {
	return githubRun{
		ID: v.ID.String(), Attempt: v.Attempt, Number: v.Number, Ref: strings.TrimPrefix(v.Ref, "refs/tags/"),
		Status: v.Status, Conclusion: v.Conclusion, Created: v.Created,
	}
}

type githubActionsClient struct {
	http *http.Client
	mu   sync.Mutex
	runs map[string]*githubCacheEntry
}

type githubCacheEntry struct {
	ready   chan struct{}
	expires time.Time
	items   []githubRun
	err     error
}

func newGitHubActionsClient() *githubActionsClient {
	return &githubActionsClient{
		http: &http.Client{
			Timeout: 8 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
		runs: make(map[string]*githubCacheEntry),
	}
}

func validGitHubRepo(repo string) bool {
	_, name, _ := strings.Cut(repo, "/")
	return githubRepoPattern.MatchString(repo) && name != "." && name != ".."
}

func githubWorkflowPath(binding store.GitHubBinding) string {
	return "/repos/" + binding.Repository + "/actions/workflows/" + binding.Workflow + "/runs"
}

func (c *githubActionsClient) get(ctx context.Context, path string, query url.Values, token string, dst any) error {
	endpoint := url.URL{Scheme: "https", Host: "api.github.com", Path: path, RawQuery: query.Encode()}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", "Release-Dispatcher")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return issue(502, "github_unavailable", "无法连接 GitHub，请稍后重试。")
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusTooManyRequests ||
		(resp.StatusCode == http.StatusForbidden && (resp.Header.Get("X-RateLimit-Remaining") == "0" || resp.Header.Get("Retry-After") != "")):
		return issue(503, "github_rate_limited", "GitHub 查询达到限额，请稍后重试。")
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return issue(502, "github_access_denied", "GitHub 拒绝访问，请检查 Token 和 Actions 读取权限。")
	case resp.StatusCode == http.StatusNotFound:
		return issue(502, "github_not_found", "GitHub 找不到此资源，请检查仓库、Workflow 和读取权限。")
	case resp.StatusCode != http.StatusOK:
		return issue(502, "github_unavailable", "GitHub 暂时无法返回构建状态。")
	}
	decoder := json.NewDecoder(http.MaxBytesReader(nil, resp.Body, 4<<20))
	if err := decoder.Decode(dst); err != nil || decoder.Decode(new(any)) != io.EOF {
		return issue(502, "github_invalid_response", "GitHub 返回了无法读取的构建状态。")
	}
	return nil
}

func (c *githubActionsClient) recent(ctx context.Context, binding store.GitHubBinding, token string) ([]githubRun, error) {
	query := url.Values{"per_page": {"50"}}
	if binding.TagPrefix != "" {
		query.Set("event", "push")
	}
	var result struct {
		Items []githubAPIRun `json:"workflow_runs"`
	}
	if err := c.get(ctx, githubWorkflowPath(binding), query, token, &result); err != nil {
		return nil, err
	}
	if result.Items == nil {
		return nil, issue(502, "github_invalid_response", "GitHub 返回了无法读取的运行列表。")
	}
	items := make([]githubRun, 0, 8)
	for _, raw := range result.Items {
		run := raw.view()
		if !githubRunIDPattern.MatchString(run.ID) || run.Attempt < 1 {
			continue
		}
		if binding.TagPrefix != "" && (raw.Event != "push" || strings.HasPrefix(raw.Ref, "refs/heads/") ||
			!strings.HasPrefix(run.Ref, binding.TagPrefix)) {
			continue
		}
		items = append(items, run)
		if len(items) == cap(items) {
			break
		}
	}
	return items, nil
}

func (c *githubActionsClient) attempt(ctx context.Context, binding store.GitHubBinding, artifact *store.GitHubArtifact, token string) ([]githubRun, error) {
	path := fmt.Sprintf("/repos/%s/actions/runs/%s/attempts/%d", binding.Repository, artifact.RunID, artifact.Attempt)
	var raw githubAPIRun
	if err := c.get(ctx, path, nil, token, &raw); err != nil {
		return nil, err
	}
	run := raw.view()
	if run.ID != artifact.RunID || run.Attempt != artifact.Attempt {
		return nil, issue(502, "github_invalid_response", "GitHub 返回的运行次数与上传记录不一致。")
	}
	return []githubRun{run}, nil
}

func (c *githubActionsClient) cached(ctx context.Context, key string, fetch func(context.Context) ([]githubRun, error)) ([]githubRun, error) {
	c.mu.Lock()
	now := time.Now()
	for k, entry := range c.runs {
		if !entry.expires.IsZero() && !now.Before(entry.expires) {
			delete(c.runs, k)
		}
	}
	if entry := c.runs[key]; entry != nil {
		c.mu.Unlock()
		select {
		case <-entry.ready:
			return entry.items, entry.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if len(c.runs) >= githubCacheSize {
		c.mu.Unlock()
		return fetch(ctx)
	}
	entry := &githubCacheEntry{ready: make(chan struct{})}
	c.runs[key] = entry
	c.mu.Unlock()
	// The HTTP client has its own timeout. A closed browser must not cancel other waiters.
	entry.items, entry.err = fetch(context.WithoutCancel(ctx))
	c.mu.Lock()
	entry.expires = time.Now().Add(githubCacheTTL)
	close(entry.ready)
	c.mu.Unlock()
	return entry.items, entry.err
}

type githubBindingResponse struct {
	store.GitHubBinding
	Configured bool `json:"configured"`
	HasToken   bool `json:"hasToken"`
}

func describeGitHubBinding(binding store.GitHubBinding) githubBindingResponse {
	return githubBindingResponse{binding, binding.Repository != "", len(binding.Token) != 0}
}

func (a *app) githubBinding(ctx context.Context, slug string) (store.GitHubBinding, error) {
	binding, err := a.db.GitHubBinding(ctx, slug)
	if errors.Is(err, store.ErrNotFound) {
		return store.GitHubBinding{}, nil
	}
	return binding, err
}

func (a *app) getGitHubBinding(w http.ResponseWriter, r *http.Request) {
	p, ok := a.project(w, r)
	if !ok {
		return
	}
	binding, err := a.githubBinding(r.Context(), p.Slug)
	if err != nil {
		report(w, err)
		return
	}
	jsonResponse(w, 200, describeGitHubBinding(binding))
}

func (a *app) githubToken(binding store.GitHubBinding) (string, error) {
	if len(binding.Token) == 0 {
		return "", nil
	}
	token, err := a.unseal(binding.Token, "github-actions-"+binding.Project)
	return string(token), err
}

func (a *app) setGitHubBinding(w http.ResponseWriter, r *http.Request) {
	p, ok := a.project(w, r)
	if !ok {
		return
	}
	var input struct {
		Repository string  `json:"repository"`
		Workflow   string  `json:"workflow"`
		TagPrefix  string  `json:"tagPrefix"`
		Token      *string `json:"token"`
	}
	if !decodeJSON(w, r, &input) {
		return
	}
	repo := strings.ToLower(strings.TrimSpace(input.Repository))
	workflow, prefix := strings.TrimSpace(input.Workflow), strings.TrimSpace(input.TagPrefix)
	if !validGitHubRepo(repo) || !githubWorkflowPattern.MatchString(workflow) ||
		(prefix != "" && !githubTagPattern.MatchString(prefix)) {
		problem(w, 400, "invalid_github_binding", "请填写 owner/repo、Workflow 文件名或编号，以及可选的 Tag 前缀。")
		return
	}
	ctx := r.Context()
	current, err := a.githubBinding(ctx, p.Slug)
	if err != nil {
		report(w, err)
		return
	}
	binding := store.GitHubBinding{Project: p.Slug, Repository: repo, Workflow: workflow, TagPrefix: prefix, Revision: newToken()}
	if input.Token == nil && current.Repository == repo {
		binding.Token = current.Token
	}
	if input.Token != nil && strings.TrimSpace(*input.Token) != "" {
		token := strings.TrimSpace(*input.Token)
		if !githubTokenPattern.MatchString(token) {
			problem(w, 400, "invalid_github_token", "GitHub Token 格式不正确。")
			return
		}
		binding.Token, err = a.seal([]byte(token), "github-actions-"+p.Slug)
		if err != nil {
			report(w, err)
			return
		}
	}
	token, err := a.githubToken(binding)
	if err != nil {
		report(w, err)
		return
	}
	if _, err := a.github.recent(ctx, binding, token); err != nil {
		report(w, err)
		return
	}
	err = a.db.Transaction(ctx, func(tx *store.Store) error {
		saved, err := tx.SaveGitHubBinding(ctx, binding, current.Revision)
		if err != nil {
			return err
		}
		if !saved {
			return issue(409, "github_binding_changed", "GitHub Actions 设置已变更，请刷新后重试。")
		}
		return tx.AddActivity(ctx, webActivity(p.Slug, "settings_changed", "GitHub Actions"))
	})
	if err != nil {
		report(w, err)
		return
	}
	jsonResponse(w, 200, describeGitHubBinding(binding))
}

func (a *app) deleteGitHubBinding(w http.ResponseWriter, r *http.Request) {
	p, ok := a.project(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	err := a.db.Transaction(ctx, func(tx *store.Store) error {
		deleted, err := tx.DeleteGitHubBinding(ctx, p.Slug)
		if err != nil || !deleted {
			return err
		}
		return tx.AddActivity(ctx, webActivity(p.Slug, "settings_changed", "GitHub Actions"))
	})
	if err != nil {
		report(w, err)
		return
	}
	w.WriteHeader(204)
}

func (a *app) listGitHubRuns(w http.ResponseWriter, r *http.Request) {
	p, ok := a.project(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	binding, err := a.githubBinding(ctx, p.Slug)
	if err != nil {
		report(w, err)
		return
	}
	response := struct {
		Configured bool        `json:"configured"`
		Repository string      `json:"repository"`
		Items      []githubRun `json:"items"`
	}{Configured: binding.Repository != "", Repository: binding.Repository, Items: []githubRun{}}
	if response.Configured {
		token, err := a.githubToken(binding)
		if err != nil {
			report(w, err)
			return
		}
		response.Items, err = a.github.cached(ctx, binding.Revision, func(ctx context.Context) ([]githubRun, error) {
			return a.github.recent(ctx, binding, token)
		})
		if err != nil {
			report(w, err)
			return
		}
		if len(response.Items) != 0 {
			response.Items, err = a.markLinkedGitHubRuns(ctx, p.Slug, binding.Repository, response.Items)
			if err != nil {
				report(w, err)
				return
			}
		}
	}
	jsonResponse(w, 200, response)
}

func (a *app) markLinkedGitHubRuns(ctx context.Context, slug, repo string, runs []githubRun) ([]githubRun, error) {
	ids := make([]string, len(runs))
	for i, run := range runs {
		ids[i] = run.ID
	}
	releases, err := a.db.ReleasesForGitHubRuns(ctx, slug, repo, ids)
	if err != nil {
		return nil, err
	}
	type attempt struct {
		id     string
		number int
	}
	linked := make(map[attempt]bool, len(releases))
	for _, release := range releases {
		if v := release.GitHubArtifact; v != nil {
			linked[attempt{v.RunID, v.Attempt}] = true
		}
	}
	// The shared cache contains GitHub status only. Local links can change after an upload.
	items := slices.Clone(runs)
	for i, run := range items {
		items[i].Linked = linked[attempt{run.ID, run.Attempt}]
	}
	return items, nil
}

func (a *app) releaseGitHubRun(w http.ResponseWriter, r *http.Request) {
	p, ok := a.project(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	v, err := a.db.Release(ctx, p.Slug, r.PathValue("tag"))
	if err != nil {
		report(w, err)
		return
	}
	binding, err := a.githubBinding(ctx, p.Slug)
	if err != nil {
		report(w, err)
		return
	}
	artifact := v.GitHubArtifact
	if artifact == nil || binding.Repository != artifact.Repository {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	token, err := a.githubToken(binding)
	if err != nil {
		report(w, err)
		return
	}
	key := fmt.Sprintf("%s/%s/%d", binding.Revision, artifact.RunID, artifact.Attempt)
	items, err := a.github.cached(ctx, key, func(ctx context.Context) ([]githubRun, error) {
		return a.github.attempt(ctx, binding, artifact, token)
	})
	if err != nil {
		report(w, err)
		return
	}
	jsonResponse(w, 200, items[0])
}

func githubArtifactFromHeaders(headers http.Header) (*store.GitHubArtifact, error) {
	repo := strings.ToLower(headers.Get("X-GitHub-Repository"))
	runID := headers.Get("X-GitHub-Run-ID")
	attempt := headers.Get("X-GitHub-Run-Attempt")
	sha := strings.ToLower(headers.Get("X-GitHub-SHA"))
	if repo == "" && runID == "" && attempt == "" && sha == "" {
		return nil, nil
	}
	n, err := strconv.Atoi(attempt)
	if !validGitHubRepo(repo) || !githubRunIDPattern.MatchString(runID) || err != nil || n < 1 || !githubSHA40Pattern.MatchString(sha) {
		return nil, issue(400, "invalid_github_run", "GitHub Actions 运行信息不完整或格式不正确。")
	}
	return &store.GitHubArtifact{Repository: repo, RunID: runID, Attempt: n, SHA: sha}, nil
}
