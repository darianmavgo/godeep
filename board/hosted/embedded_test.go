//go:build !godeep

package hosted

import (
	"context"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	"godeep/kernel"
	"godeep/kernel/proc"
	"godeep/pkg/hostipc"
)

func spawnEmbeddedClient(fn func(context.Context)) bool {
	proc.Kthread("test-embedded-ipc", func() { fn(context.Background()) })
	return true
}

func TestEmbeddedKernelIPC(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	dataDir := t.TempDir()
	hostDir := t.TempDir()
	t.Setenv("GODEEP_USER_DATA", dataDir)

	emb, err := StartEmbedded(ctx, EmbeddedConfig{
		Info:    "hosted/embedded-test",
		DataDir: dataDir,
		HostDir: hostDir,
		NoNet:   true,
	}, kernel.Boot)
	if err != nil {
		t.Fatalf("StartEmbedded: %v", err)
	}
	defer func() {
		stopCtx, stopCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer stopCancel()
		if err := emb.Stop(stopCtx); err != nil {
			t.Errorf("Stop: %v", err)
		}
	}()

	c1Conn, err := emb.Dial()
	if err != nil {
		t.Fatalf("Dial 1: %v", err)
	}
	c1 := hostipc.NewClient(c1Conn, spawnEmbeddedClient)
	defer c1.Close()

	c2Conn, err := emb.Dial()
	if err != nil {
		t.Fatalf("Dial 2: %v", err)
	}
	c2 := hostipc.NewClient(c2Conn, spawnEmbeddedClient)
	defer c2.Close()

	var ping hostipc.PingResult
	if err := c1.Call(ctx, "daemon.ping", nil, &ping); err != nil {
		t.Fatalf("daemon.ping: %v", err)
	}
	if ping.Version == "" || ping.HostPid == 0 {
		t.Fatalf("unexpected ping: version=%q host_pid=%d", ping.Version, ping.HostPid)
	}

	var cat hostipc.CatalogResult
	if err := c2.Call(ctx, "catalog.get", nil, &cat); err != nil {
		t.Fatalf("catalog.get: %v", err)
	}
	if !strings.Contains(cat.Board, "embedded") {
		t.Fatalf("catalog board = %q, want embedded", cat.Board)
	}

	var procs hostipc.ProcList
	if err := c1.Call(ctx, "proc.list", nil, &procs); err != nil {
		t.Fatalf("proc.list: %v", err)
	}
	if len(procs.Procs) == 0 {
		t.Fatal("proc.list returned empty")
	}

	var uiTarget hostipc.UITargetResult
	if err := c2.Call(ctx, "ui.target", &hostipc.UITargetParams{Target: "ios_arm64"}, &uiTarget); err != nil {
		t.Fatalf("ui.target(ios_arm64): %v", err)
	}
	if uiTarget.Target != "ios_arm64" || uiTarget.Fields["daemon_binary"] != "GoDeepCore.xcframework" {
		t.Fatalf("unexpected ui.target(ios_arm64): target=%q daemon_binary=%q", uiTarget.Target, uiTarget.Fields["daemon_binary"])
	}

	_, dataCh, respCh, err := c1.OpenStream(ctx, "exec.run", &hostipc.ExecParams{Cmd: "echo hello-ios"})
	if err != nil {
		t.Fatalf("exec.run: %v", err)
	}
	var out strings.Builder
	for chunk := range dataCh {
		out.Write(chunk)
	}
	rh := <-respCh
	if rh == nil || !rh.Ok {
		errText := ""
		if rh != nil {
			errText = rh.Error
		}
		t.Fatalf("exec.run failed: %s", errText)
	}
	var er hostipc.ExecResult
	if err := proto.Unmarshal(rh.Result, &er); err != nil {
		t.Fatalf("unmarshal ExecResult: %v", err)
	}
	if er.ExitCode != 0 || !strings.Contains(out.String(), "hello-ios") {
		t.Fatalf("exec.run got exit=%d out=%q", er.ExitCode, out.String())
	}
}
