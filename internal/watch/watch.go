// Package watch polls PRs and turns new activity into events.
package watch

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/amaan-bhati/pr-review-notifier/internal/github"
)

// Kind is the type of activity.
type Kind string

const (
	Commented        Kind = "commented"
	CodeComment      Kind = "code-comment"
	Approved         Kind = "approved"
	ChangesRequested Kind = "changes-requested"
	Reviewed         Kind = "reviewed"
)

// Event is one new thing that happened on a PR.
type Event struct {
	Kind    Kind      `json:"kind"`
	Repo    string    `json:"repo"`
	Number  int       `json:"number"`
	Title   string    `json:"title"`
	Actor   string    `json:"actor"`
	Body    string    `json:"body"`
	Path    string    `json:"path,omitempty"`
	URL     string    `json:"url"`
	At      time.Time `json:"at"`
	eventID string
}

// Headline is a one line description.
func (e Event) Headline() string {
	verb := map[Kind]string{
		Commented:        "commented on",
		CodeComment:      "left a code comment on",
		Approved:         "approved",
		ChangesRequested: "requested changes on",
		Reviewed:         "reviewed",
	}[e.Kind]
	return fmt.Sprintf("%s %s %s#%d", e.Actor, verb, e.Repo, e.Number)
}

// State remembers what was already notified, per PR.
type State struct {
	Seen    map[string]map[string]bool `json:"seen"`
	Checked map[string]time.Time       `json:"checked"`
	path    string
}

// DefaultStatePath is ~/.config/prwatch/state.json.
func DefaultStatePath() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		dir = "."
	}
	return filepath.Join(dir, "prwatch", "state.json")
}

// LoadState reads state, or returns an empty one.
func LoadState(path string) (*State, error) {
	s := &State{Seen: map[string]map[string]bool{}, Checked: map[string]time.Time{}, path: path}
	b, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, s); err != nil {
		return nil, fmt.Errorf("corrupt state file %s: %w", path, err)
	}
	if s.Seen == nil {
		s.Seen = map[string]map[string]bool{}
	}
	if s.Checked == nil {
		s.Checked = map[string]time.Time{}
	}
	return s, nil
}

// Save writes state atomically.
func (s *State) Save() error {
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

// Options control polling.
type Options struct {
	Query        string // GitHub search query for PRs to watch
	Me           string // authenticated login, used to skip own activity
	IncludeSelf  bool
	IncludeBots  bool
	Repos        []string // optional owner/name allow list
	NotifyOnSeed bool     // notify existing activity on the first poll of a PR
}

// Watcher polls GitHub.
type Watcher struct {
	GH    *github.Client
	State *State
	Opt   Options
}

// Poll checks every watched PR once and returns new events, oldest first.
func (w *Watcher) Poll() ([]Event, int, error) {
	prs, err := w.GH.OpenPRs(w.Opt.Query)
	if err != nil {
		return nil, 0, err
	}
	var (
		events []Event
		errs   []error
		mu     sync.Mutex
		wg     sync.WaitGroup
		sem    = make(chan struct{}, 8)
		done   = map[string]time.Time{}
	)
	watched := 0
	for _, pr := range prs {
		if !w.allowed(pr.Repo()) {
			continue
		}
		watched++
		key := fmt.Sprintf("%s#%d", pr.Repo(), pr.Number)
		if last, ok := w.State.Checked[key]; ok && pr.UpdatedAt.Before(last.Add(-2*time.Minute)) {
			continue // nothing happened on this PR since the last poll
		}
		seen, known := w.State.Seen[key]
		if !known {
			seen = map[string]bool{}
			w.State.Seen[key] = seen
		}
		since := w.State.Checked[key]
		wg.Add(1)
		sem <- struct{}{}
		go func(pr github.PR) {
			defer func() { <-sem; wg.Done() }()
			started := time.Now()
			evs, err := w.pollPR(pr, seen, known, since)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", key, err))
				return
			}
			done[key] = started
			events = append(events, evs...)
		}(pr)
	}
	wg.Wait()
	for k, t := range done {
		w.State.Checked[k] = t
	}
	sortByTime(events)
	if err := w.State.Save(); err != nil {
		errs = append(errs, err)
	}
	return events, watched, errors.Join(errs...)
}

func (w *Watcher) allowed(repo string) bool {
	if len(w.Opt.Repos) == 0 {
		return true
	}
	for _, r := range w.Opt.Repos {
		if strings.EqualFold(r, repo) {
			return true
		}
	}
	return false
}

// pollPR fetches one PR's activity. seen is owned by this PR only, so it is
// safe to mutate from the PR's goroutine.
func (w *Watcher) pollPR(pr github.PR, seen map[string]bool, known bool, since time.Time) ([]Event, error) {
	if known && !since.IsZero() {
		since = since.Add(-2 * time.Minute) // overlap guards against clock skew
	} else {
		since = time.Time{}
	}

	base := Event{Repo: pr.Repo(), Number: pr.Number, Title: pr.Title}
	var found []Event

	comments, err := w.GH.IssueComments(pr.Repo(), pr.Number, since)
	if err != nil {
		return nil, err
	}
	for _, c := range comments {
		e := base
		e.Kind, e.Actor, e.Body, e.URL, e.At, e.eventID = Commented, c.User.Login, c.Body, c.HTMLURL, c.CreatedAt, fmt.Sprintf("c%d", c.ID)
		found = append(found, w.keep(e, c.User)...)
	}

	inline, err := w.GH.ReviewComments(pr.Repo(), pr.Number, since)
	if err != nil {
		return nil, err
	}
	for _, c := range inline {
		e := base
		e.Kind, e.Actor, e.Body, e.Path, e.URL, e.At, e.eventID = CodeComment, c.User.Login, c.Body, c.Path, c.HTMLURL, c.CreatedAt, fmt.Sprintf("rc%d", c.ID)
		found = append(found, w.keep(e, c.User)...)
	}

	reviews, err := w.GH.Reviews(pr.Repo(), pr.Number)
	if err != nil {
		return nil, err
	}
	for _, r := range reviews {
		e := base
		e.Actor, e.Body, e.URL, e.At, e.eventID = r.User.Login, r.Body, r.HTMLURL, r.SubmittedAt, fmt.Sprintf("r%d", r.ID)
		switch r.State {
		case "APPROVED":
			e.Kind = Approved
		case "CHANGES_REQUESTED":
			e.Kind = ChangesRequested
		case "COMMENTED":
			if strings.TrimSpace(r.Body) == "" {
				seen[e.eventID] = true // inline comments already cover it
				continue
			}
			e.Kind = Reviewed
		default:
			continue
		}
		found = append(found, w.keep(e, r.User)...)
	}

	var fresh []Event
	for _, e := range found {
		if seen[e.eventID] {
			continue
		}
		seen[e.eventID] = true
		if known || w.Opt.NotifyOnSeed {
			fresh = append(fresh, e)
		}
	}
	return fresh, nil
}

func (w *Watcher) keep(e Event, u github.User) []Event {
	if !w.Opt.IncludeSelf && strings.EqualFold(u.Login, w.Opt.Me) {
		return nil
	}
	if !w.Opt.IncludeBots && (u.Type == "Bot" || strings.HasSuffix(u.Login, "[bot]")) {
		return nil
	}
	return []Event{e}
}

func sortByTime(ev []Event) {
	for i := 1; i < len(ev); i++ {
		for j := i; j > 0 && ev[j].At.Before(ev[j-1].At); j-- {
			ev[j], ev[j-1] = ev[j-1], ev[j]
		}
	}
}
