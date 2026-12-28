// Package github is a tiny REST client for the endpoints prwatch needs.
package github

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"time"
)

// Client talks to the GitHub REST API.
type Client struct {
	Token   string
	BaseURL string
	HTTP    *http.Client
}

// User is a GitHub account.
type User struct {
	Login string `json:"login"`
	Type  string `json:"type"`
}

// PR is an open pull request found by search.
type PR struct {
	Number    int       `json:"number"`
	Title     string    `json:"title"`
	HTMLURL   string    `json:"html_url"`
	RepoURL   string    `json:"repository_url"`
	User      User      `json:"user"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Repo returns owner/name.
func (p PR) Repo() string {
	return strings.TrimPrefix(p.RepoURL, "https://api.github.com/repos/")
}

// Comment is an issue comment or an inline review comment.
type Comment struct {
	ID        int64     `json:"id"`
	User      User      `json:"user"`
	Body      string    `json:"body"`
	HTMLURL   string    `json:"html_url"`
	Path      string    `json:"path"`
	CreatedAt time.Time `json:"created_at"`
}

// Review is a submitted pull request review.
type Review struct {
	ID          int64     `json:"id"`
	User        User      `json:"user"`
	Body        string    `json:"body"`
	State       string    `json:"state"` // APPROVED, CHANGES_REQUESTED, COMMENTED, DISMISSED
	HTMLURL     string    `json:"html_url"`
	SubmittedAt time.Time `json:"submitted_at"`
}

// ResolveToken uses GITHUB_TOKEN, then GH_TOKEN, then `gh auth token`.
func ResolveToken() (string, error) {
	for _, k := range []string{"PRWATCH_TOKEN", "GITHUB_TOKEN", "GH_TOKEN"} {
		if v := strings.TrimSpace(os.Getenv(k)); v != "" {
			return v, nil
		}
	}
	if out, err := exec.Command("gh", "auth", "token").Output(); err == nil {
		if t := strings.TrimSpace(string(out)); t != "" {
			return t, nil
		}
	}
	return "", errors.New("no GitHub token: set GITHUB_TOKEN or run `gh auth login`")
}

// New builds a client.
func New(token string) *Client {
	base := os.Getenv("GITHUB_API_URL")
	if base == "" {
		base = "https://api.github.com"
	}
	return &Client{Token: token, BaseURL: strings.TrimRight(base, "/"), HTTP: &http.Client{Timeout: 20 * time.Second}}
}

func (c *Client) get(path string, out any) error {
	req, err := http.NewRequest(http.MethodGet, c.BaseURL+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", "prwatch")
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		if resp.StatusCode == http.StatusForbidden && resp.Header.Get("X-RateLimit-Remaining") == "0" {
			return fmt.Errorf("GitHub rate limit hit, resets at %s", resp.Header.Get("X-RateLimit-Reset"))
		}
		return fmt.Errorf("GET %s: %s: %s", path, resp.Status, strings.TrimSpace(string(body)))
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

// Me returns the authenticated user.
func (c *Client) Me() (User, error) {
	var u User
	return u, c.get("/user", &u)
}

// OpenPRs returns open PRs matching a search query.
// The default query is the user's own open PRs.
func (c *Client) OpenPRs(query string) ([]PR, error) {
	var res struct {
		Items []PR `json:"items"`
	}
	q := url.QueryEscape(query)
	if err := c.get("/search/issues?per_page=100&sort=updated&q="+q, &res); err != nil {
		return nil, err
	}
	return res.Items, nil
}

// IssueComments returns conversation comments on a PR since t.
func (c *Client) IssueComments(repo string, n int, since time.Time) ([]Comment, error) {
	var out []Comment
	p := fmt.Sprintf("/repos/%s/issues/%d/comments?per_page=100%s", repo, n, sinceParam(since))
	return out, c.get(p, &out)
}

// ReviewComments returns inline code comments on a PR since t.
func (c *Client) ReviewComments(repo string, n int, since time.Time) ([]Comment, error) {
	var out []Comment
	p := fmt.Sprintf("/repos/%s/pulls/%d/comments?per_page=100&sort=created&direction=desc%s", repo, n, sinceParam(since))
	return out, c.get(p, &out)
}

// Reviews returns submitted reviews on a PR (newest last).
func (c *Client) Reviews(repo string, n int) ([]Review, error) {
	var out []Review
	return out, c.get(fmt.Sprintf("/repos/%s/pulls/%d/reviews?per_page=100", repo, n), &out)
}

func sinceParam(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return "&since=" + t.UTC().Format("2006-01-02T15:04:05Z")
}
