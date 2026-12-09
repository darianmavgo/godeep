package hostipc_test

import (
	"bytes"
	"context"
	"net"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	"godeep/kernel/proc"
	"godeep/pkg/hostipc"
)

func TestHostIPCConcurrentCallsStreamsAndCancel(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	tab := proc.NewTable()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()

	srv := tab.Spawn(ctx, 0, proc.Spec{
		Name: "test-hostipc",
		Main: func(pctx context.Context, p *proc.Proc) error {
			return hostipc.Serve(pctx, ln, p.Go, func(sctx context.Context, method string, params []byte, st *hostipc.Stream) (any, error) {
				switch method {
				case "echo":
					var in hostipc.ExecParams
					_ = proto.Unmarshal(params, &in)
					return &hostipc.ExecResult{ErrorText: in.Cmd}, nil
				case "upper_stream":
					if err := st.SendResponse(true, &hostipc.Subscribed{Subscribed: true}, ""); err != nil {
						return hostipc.ErrAlreadyResponded, nil
					}
					for {
						select {
						case <-sctx.Done():
							return hostipc.ErrAlreadyResponded, nil
						case chunk, ok := <-st.Input():
							if !ok {
								_ = st.SendClose()
								return hostipc.ErrAlreadyResponded, nil
							}
							_ = st.WriteData(bytes.ToUpper(chunk))
						}
					}
				case "hang":
					<-sctx.Done()
					return nil, sctx.Err()
				default:
					return nil, nil
				}
			})
		},
	})
	defer srv.Kill()

	cliConn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer cliConn.Close()

	cliProc := tab.Spawn(ctx, 0, proc.Spec{
		Name: "test-cli",
		Main: func(pctx context.Context, p *proc.Proc) error {
			cl := hostipc.NewClient(cliConn, p.Go)
			defer cl.Close()

			// 1. Concurrent unary RPCs over a single multiplexed connection.
			const workers = 8
			errs := make(chan error, workers)
			for i := range workers {
				msg := strings.Repeat("x", i+1)
				p.Go(func(wctx context.Context) {
					var out hostipc.ExecResult
					if err := cl.Call(wctx, "echo", &hostipc.ExecParams{Cmd: msg}, &out); err != nil {
						errs <- err
						return
					}
					if out.ErrorText != msg {
						errs <- context.DeadlineExceeded
						return
					}
					errs <- nil
				})
			}
			for range workers {
				if err := <-errs; err != nil {
					return err
				}
			}

			// 2. Bidirectional stream.
			id, dataCh, respCh, err := cl.OpenStream(pctx, "upper_stream", nil)
			if err != nil {
				return err
			}
			rh := <-respCh
			if rh == nil || !rh.Ok {
				return context.Canceled
			}
			if err := cl.SendData(id, []byte("hello godeep")); err != nil {
				return err
			}
			got := <-dataCh
			if string(got) != "HELLO GODEEP" {
				t.Errorf("got %q, want HELLO GODEEP", string(got))
			}
			_ = cl.SendClose(id)
			for range dataCh {
			}

			// 3. Prompt cancellation via FrameCancel.
			cctx, ccancel := context.WithCancel(pctx)
			_, _, _, err = cl.OpenStream(cctx, "hang", nil)
			if err != nil {
				ccancel()
				return err
			}
			ccancel()
			return nil
		},
	})

	if err := cliProc.Wait(ctx); err != nil {
		t.Fatalf("client proc failed: %v", err)
	}
}
