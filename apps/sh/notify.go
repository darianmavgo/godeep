package sh

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"godeep/kernel/proc"
	"godeep/pkg/settings"
)

// Notifications are rows in godeep.db (pkg/settings desktop.go). Posting
// one is adding a row, from any program and any session, with or without a
// desktop. The desktop shows new rows as banners (unless it is quiet) and
// keeps them in the clock's menu until they are cleared.

func init() {
	builtins["notify"] = builtin{"notify [-a APP] [-r COMMAND] TITLE [TEXT] | ls | clear [N]: show a notification; a click on it runs COMMAND in a terminal. ls numbers them, newest first", notifyCmd}
}

// notify posts a notification.
func notify(ctx context.Context, env Env, app, title, body, action string) error {
	st, err := godeepDB(ctx, env)
	if err != nil {
		return err
	}
	_, err = st.AddNotification(ctx, settings.Notification{App: app, Title: title, Body: body, Action: action, Created: wallNow(env)()})
	return err
}

func notifyCmd(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	usage := errors.New("usage: notify [-a APP] [-r COMMAND] TITLE [TEXT] | ls | clear [N]")
	if len(args) == 0 {
		return usage
	}
	switch {
	case args[0] == "ls" && len(args) == 1, args[0] == "clear" && len(args) <= 2:
		st, err := godeepDB(ctx, env)
		if err != nil {
			return err
		}
		if args[0] == "clear" && len(args) == 1 {
			return st.ClearNotifications(ctx, 0)
		}
		all, err := st.Notifications(ctx, 200)
		if err != nil {
			return err
		}
		if args[0] == "clear" {
			n, err := strconv.Atoi(args[1])
			if err != nil || n < 1 || n > len(all) {
				return fmt.Errorf("notify: no number %s (see notify ls)", args[1])
			}
			return st.ClearNotifications(ctx, all[n-1].ID)
		}
		if len(all) == 0 {
			fmt.Fprintln(env.out(), "no notifications")
			return nil
		}
		w := table(env.out())
		for i, n := range all {
			fmt.Fprintf(w, "%d\t%s\t%s\t%s\t%s\n", i+1, n.Created.In(deskZone()).Format("2006-01-02 15:04"), n.App, n.Title, n.Body)
		}
		return w.Flush()
	}
	app, action := "sh", ""
	for len(args) > 1 && (args[0] == "-a" || args[0] == "-r") {
		if args[0] == "-a" {
			app = args[1]
		} else {
			action = args[1]
		}
		args = args[2:]
	}
	if len(args) == 0 {
		return usage
	}
	return notify(ctx, env, app, args[0], strings.Join(args[1:], " "), action)
}

// ago is how long before now t was, short.
func ago(now, t time.Time) string {
	d := now.Sub(t)
	switch {
	case d < time.Minute:
		return "now"
	case d < time.Hour:
		return fmt.Sprintf("%d min ago", int(d/time.Minute))
	case d < 24*time.Hour:
		return fmt.Sprintf("%d h ago", int(d/time.Hour))
	}
	return t.Format("2 Jan")
}

const (
	centerShown = 8 // in the clock's menu
	centerClear = "Clear notifications"
)

// centerLines is the notification list as menu lines; line i+2 is all[i].
func centerLines(all []settings.Notification, now time.Time) []string {
	if len(all) == 0 {
		return []string{"", "No notifications"}
	}
	lines := []string{"", "Notifications"}
	for _, n := range all[:min(len(all), centerShown)] {
		text := n.Title
		if n.Body != "" {
			text += ": " + n.Body
		}
		if r := []rune(text); len(r) > 48 {
			text = string(r[:47]) + "…"
		}
		lines = append(lines, text+"\t"+n.App+" · "+ago(now, n.Created))
	}
	return append(lines, centerClear)
}
