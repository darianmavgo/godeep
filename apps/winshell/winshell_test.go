package winshell

import (
	"bytes"
	"context"
	"strings"
	"testing"

	ws "godeep/pkg/winshell"
)

func TestRunWithPureCommands(t *testing.T) {
	ctx := context.Background()
	mgr := ws.Default()

	var buf bytes.Buffer
	if err := RunWith(ctx, mgr, nil, []string{"search", "2+2*10"}, &buf); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "= 22") {
		t.Fatalf("expected inline calc result in search output, got:\n%s", buf.String())
	}

	buf.Reset()
	if err := RunWith(ctx, mgr, nil, []string{"status"}, &buf); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "Platform") || !strings.Contains(buf.String(), "Journal Entries") {
		t.Fatalf("unexpected status output:\n%s", buf.String())
	}

	buf.Reset()
	if err := RunWith(ctx, mgr, nil, []string{"journal", "list"}, &buf); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "journal") {
		t.Fatalf("unexpected journal output:\n%s", buf.String())
	}
}
