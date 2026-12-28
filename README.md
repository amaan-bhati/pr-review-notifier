# prwatch 🔔

**Monitor your PRs and get notified when someone comments, reviews or requests changes.**

A tiny Go CLI that polls GitHub and pings you on your desktop, in the terminal, in Slack/Discord, or through any shell command you like. No server, no GitHub App, just your existing `gh` login.

```text
❌ nehagup requested changes on keploy/keploy#2538  14:02
   feat: add mock deduplication
   > Can we move this behind a flag?
   https://github.com/keploy/keploy/pull/2538#pullrequestreview-...

💬 ayushman31 commented on keploy/devrel-program#34  14:05
   docs: add onboarding guide
   > LGTM after the typo fix
```

| Event | Icon |
| --- | --- |
| Conversation comment | 💬 |
| Inline code comment | 📝 |
| Approved | ✅ |
| Changes requested | ❌ |
| Review with a summary | 👀 |

---

## Quick start

```bash
# 1. log in once (or export GITHUB_TOKEN)
gh auth login

# 2. install
git clone https://github.com/amaan-bhati/pr-review-notifier.git
cd pr-review-notifier
./install.sh                  # builds to ~/.local/bin/prwatch

# 3. run
prwatch
```

The first poll only records existing activity, so you are not flooded. From then on, every new comment or review triggers a notification.

**Run it in the background on login** (launchd on macOS, systemd on Linux):

```bash
./install.sh --service -- --interval 2m
./install.sh --uninstall      # stop and remove
```

---

## Usage

```bash
prwatch                                   # watch your open PRs, poll every 60s
prwatch --once                            # check once and exit (cron friendly)
prwatch --reviewing                       # also PRs you review or are mentioned in
prwatch --repo keploy/keploy,keploy/docs  # only these repos
prwatch --interval 5m                     # slower polling
prwatch --backfill                        # also notify activity that already exists
prwatch --webhook https://hooks.slack.com/services/XXX   # push to Slack / Discord
prwatch --json                            # JSON lines, pipe into anything
prwatch --query 'is:pr is:open author:@me label:urgent'  # any GitHub search
```

### Shell hooks

`--exec` runs a shell command for every event with the details in environment variables:

```bash
# speak it out loud (macOS)
prwatch --exec 'say "$PRWATCH_ACTOR $PRWATCH_KIND your PR"'

# open change requests straight in the browser
prwatch --exec '[ "$PRWATCH_KIND" = changes-requested ] && open "$PRWATCH_URL"'

# keep a log
prwatch --exec 'echo "$(date +%T) $PRWATCH_HEADLINE $PRWATCH_URL" >> ~/pr.log'
```

| Variable | Example |
| --- | --- |
| `PRWATCH_KIND` | `commented`, `code-comment`, `approved`, `changes-requested`, `reviewed` |
| `PRWATCH_REPO` / `PRWATCH_NUMBER` | `keploy/keploy` / `2538` |
| `PRWATCH_ACTOR` | `nehagup` |
| `PRWATCH_TITLE` / `PRWATCH_BODY` / `PRWATCH_PATH` | PR title, comment text, file of an inline comment |
| `PRWATCH_URL` | direct link to the comment or review |
| `PRWATCH_HEADLINE` | `nehagup requested changes on keploy/keploy#2538` |

### Flags

| Flag | Default | Description |
| --- | --- | --- |
| `--interval` | `60s` | Time between polls (min 15s) |
| `--once` | `false` | Poll once and exit |
| `--query` | `is:pr is:open author:@me archived:false` | GitHub search selecting PRs |
| `--reviewing` | `false` | Watch every open PR that involves you |
| `--repo` | | Comma separated `owner/name` allow list |
| `--include-self` | `false` | Notify about your own comments too |
| `--include-bots` | `false` | Notify about bots (CI, dependabot, ...) |
| `--backfill` | `false` | Notify existing activity on first sight |
| `--no-desktop` | `false` | Disable desktop notifications |
| `--webhook` | `$PRWATCH_WEBHOOK` | Slack/Discord/Mattermost compatible URL |
| `--exec` | | Shell command per event |
| `--json` | `false` | JSON lines output |
| `--state` | `<config dir>/prwatch/state.json` | Where seen events are stored |

**Auth order:** `PRWATCH_TOKEN`, `GITHUB_TOKEN`, `GH_TOKEN`, then `gh auth token`. A classic token needs `repo` scope for private repos. GitHub Enterprise: set `GITHUB_API_URL`.

**Desktop notifications:** macOS uses `osascript` (or `terminal-notifier` if installed, which makes them clickable), Linux uses `notify-send`, Windows uses the BurntToast PowerShell module.

---

## How it works

```mermaid
flowchart LR
    T((every --interval)) --> S[GitHub search<br/>is:pr is:open author:@me]
    S --> P{for each PR}
    P --> C[issue comments<br/>since last check]
    P --> I[inline review comments<br/>since last check]
    P --> R[reviews]
    C & I & R --> F{new event id?<br/>not you, not a bot}
    F -- seen --> X[skip]
    F -- new --> ST[(state.json)]
    F -- new --> N[notifiers]
    N --> N1[terminal / JSON]
    N --> N2[desktop]
    N --> N3[webhook]
    N --> N4[--exec shell hook]
```

- **Polling, not webhooks:** works for any repo you can read, behind any firewall, with zero setup on the repo side.
- **Dedupe:** every comment and review id is stored per PR in `state.json`, so restarts never re-notify.
- **Cheap on rate limits:** comment endpoints use `since=<last check>`; about 1 search + 3 calls per PR per poll, fine for a normal number of your own PRs at the default interval. `--reviewing` can match dozens of PRs, so pair it with `--interval 5m` to stay under the 5000/hour limit.
- **Quiet by default:** your own activity, bots and empty "commented" reviews (already covered by their inline comments) are skipped.

### Layout

```text
main.go                    # flags, poll loop, signal handling
install.sh                 # build, install, launchd/systemd service
internal/github/github.go  # minimal REST client + token resolution
internal/watch/watch.go    # polling, state, event detection
internal/notify/notify.go  # terminal, desktop, webhook, shell notifiers
```

Built with Go's standard library only. No dependencies.
