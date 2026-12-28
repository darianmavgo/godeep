package kernel

import (
	"bytes"
	"context"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"godeep/apps/sh"
	"godeep/kernel/proc"
	"github.com/darianmavgo/hostui/hostipc"
)

func TestKernelHostIPCEndToEnd(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()

	inCh := make(chan byte)
	shutCh := make(chan struct{})
	hub := hostipc.NewUIHub()

	bootDone := make(chan error, 1)
	proc.Kthread("test-boot", func() {
		bootDone <- Boot(ctx, Board{
			Info:     "test-hosted",
			Console:  Console{In: inCh, Out: io.Discard},
			Shutdown: shutCh,
			NoNet:    true,
			Control:  ln,
			UIHub:    hub,
			HostPID:  4242,
		})
	})

	var cliConn net.Conn
	for range 50 {
		cliConn, err = net.DialTimeout("tcp", ln.Addr().String(), 100*time.Millisecond)
		if err == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err != nil {
		close(shutCh)
		t.Fatalf("dial hostipc: %v", err)
	}
	defer cliConn.Close()

	tab := proc.NewTable()
	runner := tab.Spawn(ctx, 0, proc.Spec{
		Name: "ipc-verifier",
		Main: func(pctx context.Context, p *proc.Proc) error {
			cl := hostipc.NewClient(cliConn, p.Go)
			defer cl.Close()

			var ping hostipc.PingResult
			if err := cl.Call(pctx, "daemon.ping", nil, &ping); err != nil {
				t.Errorf("ping: %v", err)
				return err
			}
			if ping.HostPid != 4242 {
				t.Errorf("HostPid = %d, want 4242", ping.HostPid)
			}

			var cat hostipc.CatalogResult
			if err := cl.Call(pctx, "catalog.get", nil, &cat); err != nil {
				t.Errorf("catalog.get: %v", err)
				return err
			}
			if len(cat.Commands) == 0 || len(cat.Volumes) == 0 {
				t.Errorf("unexpected empty catalog: cmds=%d vols=%d", len(cat.Commands), len(cat.Volumes))
			}

			// Write and read a file in ram: via VFS RPC.
			if err := cl.Call(pctx, "vfs.write", &hostipc.VFSWriteParams{
				Path: "ram:hello.txt",
				Text: "native-ui-vfs-check",
			}, nil); err != nil {
				t.Errorf("vfs.write: %v", err)
				return err
			}
			var rf hostipc.VFSReadResult
			if err := cl.Call(pctx, "vfs.read", &hostipc.VFSPathParams{Path: "ram:hello.txt"}, &rf); err != nil {
				t.Errorf("vfs.read: %v", err)
				return err
			}
			if rf.Text != "native-ui-vfs-check" {
				t.Errorf("vfs.read text = %q, want native-ui-vfs-check", rf.Text)
			}

			// Streaming exec.run.
			_, dataCh, respCh, err := cl.OpenStream(pctx, "exec.run", &hostipc.ExecParams{Cmd: "cat ram:hello.txt"})
			if err != nil {
				return err
			}
			var out bytes.Buffer
			for chunk := range dataCh {
				out.Write(chunk)
			}
			rh := <-respCh
			if rh == nil || !rh.Ok || !strings.Contains(out.String(), "native-ui-vfs-check") {
				errText := ""
				if rh != nil {
					errText = rh.Error
				}
				t.Errorf("exec.run ok=%v out=%q err=%s", rh != nil && rh.Ok, out.String(), errText)
			}

			// SQLite query on GODEEPDATA:godeep/godeep.db.
			var sq hostipc.SQLQueryResult
			if err := cl.Call(pctx, "sql.query", &hostipc.SQLQueryParams{
				Sql: "SELECT 1 + 1 AS sum",
			}, &sq); err != nil {
				t.Errorf("sql.query: %v", err)
				return err
			}
			if len(sq.Rows) != 1 || len(sq.Rows[0].GetCells()) < 1 || sq.Rows[0].Cells[0] != "2" {
				t.Errorf("sql.query rows = %v", sq.Rows)
			}
			return nil
		},
	})
	if err := runner.Wait(ctx); err != nil {
		t.Fatalf("verifier failed: %v", err)
	}

	close(shutCh)
	if err := <-bootDone; err != nil {
		t.Fatalf("Boot returned error: %v", err)
	}
}

// On native (no Board.Control) the service is reached only through the
// function startHostIPC returns, which sshd's forwards use (sh.Env
// HostIPC). Those clients are remote: their daemon.shutdown is refused,
// since it would power off the machine under whoever is using it.
func TestHostIPCRemoteConn(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	tab := proc.NewTable()
	halted := make(chan struct{}, 1)
	env := sh.Env{Table: tab, Boot: time.Now(), Halt: func() { halted <- struct{}{} }}
	serve := startHostIPC(ctx, tab, env, Board{Info: "native-like"})

	srv, cli := net.Pipe()
	if err := serve(ctx, srv); err != nil {
		t.Fatal(err)
	}
	runner := tab.Spawn(ctx, 0, proc.Spec{Name: "remote-ui", Main: func(pctx context.Context, p *proc.Proc) error {
		cl := hostipc.NewClient(cli, p.Go)
		defer cl.Close()
		var ping hostipc.PingResult
		if err := cl.Call(pctx, "daemon.ping", nil, &ping); err != nil || ping.Version != Release() {
			t.Errorf("ping: version=%q err=%v", ping.Version, err)
		}
		err := cl.Call(pctx, "daemon.shutdown", nil, nil)
		if err == nil || !strings.Contains(err.Error(), "not over ssh") {
			t.Errorf("remote daemon.shutdown: %v", err)
		}
		return nil
	}})
	<-runner.Done()
	select {
	case <-halted:
		t.Fatal("a remote client halted the machine")
	case <-time.After(200 * time.Millisecond):
	}
	cancel()
	if err := serve(context.Background(), srv); err == nil {
		t.Error("a stopped service took a connection")
	}
}
