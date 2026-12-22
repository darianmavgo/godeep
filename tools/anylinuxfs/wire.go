package anylinuxfs

import (
	"context"
	"io"
	"io/fs"
	"net"
	"os"
	"strconv"

	"godeep/fs/btrfs"
	"godeep/pkg/nfs3"
)

func init() {
	RegisterOpener("btrfs", func(r io.ReaderAt, opts OpenOptions) (fs.FS, error) {
		if opts.Subvol != "" {
			return btrfs.OpenSubvol(r, opts.Subvol)
		}
		return btrfs.Open(r)
	})

	SetNFSServerFactory(func(fsys fs.FS, addr string) (NFSServer, error) {
		ln, err := net.Listen("tcp", addr)
		if err != nil {
			return nil, err
		}
		ctx, cancel := context.WithCancel(context.Background())
		var nfsOpts nfs3.Options
		if u, err := strconv.ParseUint(os.Getenv("SUDO_UID"), 10, 32); err == nil && u > 0 {
			owner := &nfs3.Owner{UID: uint32(u)}
			if g, err := strconv.ParseUint(os.Getenv("SUDO_GID"), 10, 32); err == nil {
				owner.GID = uint32(g)
			}
			nfsOpts.Owner = owner
		}
		srv := nfs3.NewServer(fsys, nfsOpts)
		done := make(chan error, 1)
		go func() {
			done <- srv.Serve(ctx, ln)
		}()
		return &nfs3Handle{
			ln:     ln,
			cancel: cancel,
			done:   done,
		}, nil
	})
}

type nfs3Handle struct {
	ln     net.Listener
	cancel context.CancelFunc
	done   chan error
}

func (h *nfs3Handle) Addr() net.Addr {
	return h.ln.Addr()
}

func (h *nfs3Handle) Close() error {
	h.cancel()
	err := h.ln.Close()
	<-h.done
	if err != nil && !isNetClosed(err) {
		return err
	}
	return nil
}

func isNetClosed(err error) bool {
	return err == net.ErrClosed
}
