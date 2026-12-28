// Command prwatch monitors your pull requests and notifies you about new
// comments, reviews, approvals and change requests.
package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/amaan-bhati/pr-review-notifier/internal/github"
	"github.com/amaan-bhati/pr-review-notifier/internal/notify"
	"github.com/amaan-bhati/pr-review-notifier/internal/watch"
)

var version = "0.1.0"

const usage = `prwatch: get notified when someone comments, reviews or requests changes on your PRs

Usage:
  prwatch [flags]          watch your open PRs until Ctrl+C
  prwatch --once           check once and exit (cron friendly)
  prwatch version

Auth: PRWATCH_TOKEN, GITHUB_TOKEN or GH_TOKEN, else ` + "`gh auth token`" + `.

Flags:
`

func main() { os.Exit(run(os.Args[1:])) }

func run(args []string) int {
	if len(args) > 0 && (args[0] == "version" || args[0] == "--version") {
		fmt.Println("prwatch", version)
		return 0
	}
	fs := flag.NewFlagSet("prwatch", flag.ContinueOnError)
	fs.Usage = func() { fmt.Fprint(os.Stderr, usage); fs.PrintDefaults() }
	interval := fs.Duration("interval", 60*time.Second, "time between polls (minimum 15s)")
	once := fs.Bool("once", false, "poll once and exit")
	query := fs.String("query", "is:pr is:open author:@me archived:false", "GitHub search query selecting PRs to watch")
	repos := fs.String("repo", "", "comma separated owner/name allow list")
	reviewing := fs.Bool("reviewing", false, "also watch PRs you are requested to review")
	includeSelf := fs.Bool("include-self", false, "also notify about your own comments")
	includeBots := fs.Bool("include-bots", false, "also notify about bot comments (CI, dependabot...)")
	backfill := fs.Bool("backfill", false, "notify existing activity on PRs seen for the first time")
	noDesktop := fs.Bool("no-desktop", false, "disable desktop notifications")
	webhook := fs.String("webhook", os.Getenv("PRWATCH_WEBHOOK"), "Slack/Discord/Mattermost compatible webhook URL")
	execCmd := fs.String("exec", "", "shell command to run per event, with PRWATCH_* env vars")
	jsonOut := fs.Bool("json", false, "print events as JSON lines")
	statePath := fs.String("state", watch.DefaultStatePath(), "state file path")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if *interval < 15*time.Second {
		*interval = 15 * time.Second
	}

	token, err := github.ResolveToken()
	if err != nil {
		return fail(err)
	}
	gh := github.New(token)
	me, err := gh.Me()
	if err != nil {
		return fail(fmt.Errorf("auth check failed: %w", err))
	}
	state, err := watch.LoadState(*statePath)
	if err != nil {
		return fail(err)
	}

	q := *query
	if *reviewing {
		q = "is:pr is:open archived:false involves:@me"
	}
	opt := watch.Options{Query: q, Me: me.Login, IncludeSelf: *includeSelf, IncludeBots: *includeBots, NotifyOnSeed: *backfill}
	for _, r := range strings.Split(*repos, ",") {
		if r = strings.TrimSpace(r); r != "" {
			opt.Repos = append(opt.Repos, r)
		}
	}
	w := &watch.Watcher{GH: gh, State: state, Opt: opt}

	notifiers := []notify.Notifier{notify.Terminal{W: os.Stdout, JSON: *jsonOut, Color: isTTY(os.Stdout) && os.Getenv("NO_COLOR") == ""}}
	if !*noDesktop && !*jsonOut {
		notifiers = append(notifiers, notify.Desktop{})
	}
	if *webhook != "" {
		notifiers = append(notifiers, notify.Webhook{URL: *webhook})
	}
	if *execCmd != "" {
		notifiers = append(notifiers, notify.Shell{Command: *execCmd})
	}

	logf := func(format string, a ...any) {
		if !*jsonOut {
			fmt.Fprintf(os.Stderr, "\033[2m"+format+"\033[0m\n", a...)
		}
	}
	logf("prwatch %s · signed in as %s · query %q · every %s", version, me.Login, q, *interval)

	tick := func() {
		events, n, err := w.Poll()
		if err != nil {
			fmt.Fprintln(os.Stderr, "prwatch:", err)
		}
		for _, e := range events {
			for _, nt := range notifiers {
				if err := nt.Notify(e); err != nil {
					fmt.Fprintf(os.Stderr, "prwatch: %T: %v\n", nt, err)
				}
			}
		}
		logf("%s · watching %d PRs · %d new", time.Now().Format("15:04:05"), n, len(events))
	}

	tick()
	if *once {
		return 0
	}
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	t := time.NewTicker(*interval)
	defer t.Stop()
	for {
		select {
		case <-t.C:
			tick()
		case <-stop:
			logf("bye")
			return 0
		}
	}
}

func isTTY(f *os.File) bool {
	st, err := f.Stat()
	return err == nil && st.Mode()&os.ModeCharDevice != 0
}

func fail(err error) int {
	fmt.Fprintln(os.Stderr, "prwatch:", err)
	return 2
}
