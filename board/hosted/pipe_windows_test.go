//go:build windows && !godeep

package hosted

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/Microsoft/go-winio"

	"godeep/kernel/proc"
	"github.com/darianmavgo/hostui/hostipc"
)

func TestWindowsNamedPipeOwnerDACLAndIPC(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	sid, err := currentUserSID()
	if err != nil || sid == "" {
		t.Fatalf("currentUserSID: %v", err)
	}
	pipePath := fmt.Sprintf(`\\.\pipe\godeep-test-%s-%d`, sid, time.Now().UnixNano())
	ln, err := listenPipeAt(pipePath, sid)
	if err != nil {
		t.Fatalf("listenPipeAt(%s): %v", pipePath, err)
	}
	defer ln.Close()

	tab := proc.NewTable()
	srv := tab.Spawn(ctx, 0, proc.Spec{
		Name: "pipe-srv",
		Main: func(pctx context.Context, p *proc.Proc) error {
			return hostipc.Serve(pctx, ln, p.Go, func(_ context.Context, method string, _ []byte, _ *hostipc.Stream) (any, error) {
				return &hostipc.ExecResult{ErrorText: sid}, nil
			})
		},
	})
	defer srv.Kill()

	conn, err := winio.DialPipeContext(ctx, pipePath)
	if err != nil {
		t.Fatalf("DialPipeContext: %v", err)
	}
	defer conn.Close()

	cli := tab.Spawn(ctx, 0, proc.Spec{
		Name: "pipe-cli",
		Main: func(pctx context.Context, p *proc.Proc) error {
			cl := hostipc.NewClient(conn, p.Go)
			defer cl.Close()
			var got hostipc.ExecResult
			if err := cl.Call(pctx, "daemon.ping", nil, &got); err != nil {
				return err
			}
			if got.ErrorText != sid {
				t.Errorf("sid = %q, want %q", got.ErrorText, sid)
			}
			return nil
		},
	})
	if err := cli.Wait(ctx); err != nil {
		t.Fatalf("pipe client failed: %v", err)
	}
}
