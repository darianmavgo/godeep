package sh

import (
	"context"
	"strings"
	"testing"
)

func TestFocusCmd(t *testing.T) {
	ctx := context.Background()
	env, _, out := settingsEnv(t)
	if err := focusCmd(ctx, env, nil, []string{"block", "https://News.Ycombinator.com"}); err != nil {
		t.Fatal(err)
	}
	if err := focusCmd(ctx, env, nil, []string{"allow", "example.com"}); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := focusCmd(ctx, env, nil, nil); err != nil {
		t.Fatal(err)
	}
	status := out.String()
	if !strings.Contains(status, "off") || !strings.Contains(status, "news.ycombinator.com") || !strings.Contains(status, "example.com") {
		t.Fatalf("status:\n%s", status)
	}
	for _, cmd := range [][]string{{"ls"}, {"list"}} {
		out.Reset()
		if err := focusCmd(ctx, env, nil, cmd); err != nil {
			t.Fatal(err)
		}
		got := out.String()
		if !strings.Contains(got, "BLOCK") || !strings.Contains(got, "ALLOW") || !strings.Contains(got, "news.ycombinator.com") || !strings.Contains(got, "example.com") {
			t.Fatalf("focus %s:\n%s", cmd[0], got)
		}
		blockAt := strings.Index(got, "news.ycombinator.com")
		allowAt := strings.Index(got, "example.com")
		if blockAt < 0 || allowAt < blockAt {
			t.Fatalf("focus %s columns:\n%s", cmd[0], got)
		}
	}
	out.Reset()
	if err := focusCmd(ctx, env, nil, []string{"check", "www.news.ycombinator.com"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "on the block list") {
		t.Fatalf("check: %q", out.String())
	}
	out.Reset()
	if err := focusCmd(ctx, env, nil, []string{"check", "example.com"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "allowed") {
		t.Fatalf("allow check: %q", out.String())
	}
	if err := focusCmd(ctx, env, nil, []string{"unblock", "news.ycombinator.com"}); err != nil {
		t.Fatal(err)
	}
	if err := focusCmd(ctx, env, nil, []string{"block", "localhost"}); err == nil {
		t.Fatal("localhost was blocked")
	}
}
