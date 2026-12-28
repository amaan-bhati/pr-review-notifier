// Package notify delivers events to the terminal, the desktop, webhooks and shell hooks.
package notify

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/amaan-bhati/pr-review-notifier/internal/watch"
)

// Notifier delivers one event.
type Notifier interface {
	Notify(watch.Event) error
}

// Terminal prints events, as text or JSON lines.
type Terminal struct {
	W     io.Writer
	JSON  bool
	Color bool
}

func (t Terminal) Notify(e watch.Event) error {
	if t.JSON {
		return json.NewEncoder(t.W).Encode(e)
	}
	icon := map[watch.Kind]string{
		watch.Commented: "💬", watch.CodeComment: "📝", watch.Approved: "✅",
		watch.ChangesRequested: "❌", watch.Reviewed: "👀",
	}[e.Kind]
	bold, dim, reset := "", "", ""
	if t.Color {
		bold, dim, reset = "\033[1m", "\033[2m", "\033[0m"
	}
	fmt.Fprintf(t.W, "%s %s%s%s  %s%s%s\n", icon, bold, e.Headline(), reset, dim, e.At.Local().Format("15:04"), reset)
	fmt.Fprintf(t.W, "   %s\n", e.Title)
	if e.Path != "" {
		fmt.Fprintf(t.W, "   %s%s%s\n", dim, e.Path, reset)
	}
	if b := Snippet(e.Body, 160); b != "" {
		fmt.Fprintf(t.W, "   > %s\n", b)
	}
	fmt.Fprintf(t.W, "   %s%s%s\n\n", dim, e.URL, reset)
	return nil
}

// Desktop shows a native notification (macOS, Linux, Windows).
type Desktop struct{}

func (Desktop) Notify(e watch.Event) error {
	title := "prwatch: " + e.Headline()
	body := e.Title
	if s := Snippet(e.Body, 120); s != "" {
		body += "\n" + s
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		if p, err := exec.LookPath("terminal-notifier"); err == nil {
			cmd = exec.Command(p, "-title", "prwatch", "-subtitle", e.Headline(), "-message", body, "-open", e.URL, "-group", e.Repo)
		} else {
			script := fmt.Sprintf("display notification %s with title %s sound name \"Glass\"", quoteAS(body), quoteAS(title))
			cmd = exec.Command("osascript", "-e", script)
		}
	case "linux":
		cmd = exec.Command("notify-send", "--app-name=prwatch", title, body)
	case "windows":
		ps := fmt.Sprintf(`New-BurntToastNotification -Text %q, %q`, title, body)
		cmd = exec.Command("powershell", "-NoProfile", "-Command", ps)
	default:
		return nil
	}
	return cmd.Run()
}

func quoteAS(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

// Webhook posts {"text": ...} which Slack, Discord (/slack), Mattermost and Google Chat accept.
type Webhook struct {
	URL  string
	HTTP *http.Client
}

func (w Webhook) Notify(e watch.Event) error {
	text := fmt.Sprintf("*%s*\n<%s|%s>", e.Headline(), e.URL, e.Title)
	if s := Snippet(e.Body, 300); s != "" {
		text += "\n> " + s
	}
	payload, _ := json.Marshal(map[string]any{"text": text, "content": text, "event": e})
	client := w.HTTP
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	resp, err := client.Post(w.URL, "application/json", bytes.NewReader(payload))
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("webhook returned %s", resp.Status)
	}
	return nil
}

// Shell runs a user command through sh with the event in PRWATCH_* env vars.
type Shell struct{ Command string }

func (s Shell) Notify(e watch.Event) error {
	cmd := exec.Command("sh", "-c", s.Command)
	cmd.Env = append(os.Environ(),
		"PRWATCH_KIND="+string(e.Kind),
		"PRWATCH_REPO="+e.Repo,
		fmt.Sprintf("PRWATCH_NUMBER=%d", e.Number),
		"PRWATCH_TITLE="+e.Title,
		"PRWATCH_ACTOR="+e.Actor,
		"PRWATCH_BODY="+e.Body,
		"PRWATCH_PATH="+e.Path,
		"PRWATCH_URL="+e.URL,
		"PRWATCH_HEADLINE="+e.Headline(),
	)
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	return cmd.Run()
}

// Snippet flattens and shortens a markdown body.
func Snippet(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}
