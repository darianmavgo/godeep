package gooutside

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"path"
	"strings"

	"godeep/kernel/vfs"
)

// SanitizeFilename strips any directory traversal components, control characters,
// and characters illegal on Windows/FAT32 filesystems, returning a safe single filename.
func SanitizeFilename(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	// Split on both POSIX '/' and Windows '\' so traversal from any OS is stripped.
	s = strings.ReplaceAll(s, `\`, `/`)
	if s == "" || strings.HasSuffix(s, "/") {
		return "", fmt.Errorf("gooutside: invalid filename %q", raw)
	}
	s = path.Base(s)
	if s == "" || s == "." || s == ".." || s == "/" {
		return "", fmt.Errorf("gooutside: invalid filename %q", raw)
	}
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			continue
		}
		switch r {
		case '<', '>', ':', '"', '/', '\\', '|', '?', '*':
			b.WriteByte('_')
		default:
			b.WriteRune(r)
		}
	}
	clean := strings.TrimSpace(b.String())
	clean = strings.TrimRight(clean, ". ")
	if clean == "" || clean == "." || clean == ".." {
		return "", fmt.Errorf("gooutside: invalid filename %q", raw)
	}
	return clean, nil
}

// UniqueFilename returns base if exists(base) is false, otherwise "stem (2).ext",
// "stem (3).ext", etc.
func UniqueFilename(base string, exists func(string) bool) string {
	if !exists(base) {
		return base
	}
	ext := path.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	for i := 2; i < 10000; i++ {
		cand := fmt.Sprintf("%s (%d)%s", stem, i, ext)
		if !exists(cand) {
			return cand
		}
	}
	return fmt.Sprintf("%s-%d%s", stem, 10000, ext)
}

func guessMIME(name string) string {
	ext := strings.ToLower(path.Ext(name))
	if ext != "" {
		if m := mime.TypeByExtension(ext); m != "" {
			return m
		}
	}
	return "application/octet-stream"
}

type sendSource struct {
	meta ShareFileMeta
	open func() (io.ReadCloser, error)
}

func openSendSource(ctx context.Context, ns *vfs.NS, rawPath string) (sendSource, error) {
	if isHostOSPath(rawPath) {
		return openHostSendSource(rawPath)
	}
	if ns == nil {
		return sendSource{}, errors.New("gooutside: no filesystem available")
	}
	v, rel, err := ns.Resolve(ctx, rawPath)
	if err != nil {
		return sendSource{}, err
	}
	info, err := fs.Stat(v, rel)
	if err != nil {
		return sendSource{}, err
	}
	if info.IsDir() {
		return sendSource{}, fmt.Errorf("%s: is a directory", rawPath)
	}
	base, err := SanitizeFilename(path.Base(rel))
	if err != nil {
		return sendSource{}, err
	}
	return sendSource{
		meta: ShareFileMeta{
			Name: base,
			Size: info.Size(),
			MIME: guessMIME(base),
		},
		open: func() (io.ReadCloser, error) {
			return v.Open(rel)
		},
	}, nil
}

// saveIncomingFile writes exactly size bytes from r to inbox/filename atomically
// (via .part -> rename), verifying the trailing 32-byte SHA-256 digest if verifySHA256 is true.
func saveIncomingFile(
	ctx context.Context,
	ns *vfs.NS,
	inbox string,
	rawFilename string,
	size int64,
	r io.Reader,
	onProgress func(delta int64),
) (string, error) {
	cleanName, err := SanitizeFilename(rawFilename)
	if err != nil {
		return "", err
	}
	if isHostOSPath(inbox) {
		return saveIncomingHostFile(ctx, inbox, cleanName, size, r, onProgress)
	}
	if ns == nil {
		return "", errors.New("gooutside: no filesystems")
	}
	vol, baseRel, err := resolveVFSInbox(ctx, ns, inbox)
	if err != nil {
		return "", err
	}
	if !vfs.IsWritable(vol) {
		return "", fmt.Errorf("%s: %w", inbox, vfs.ErrReadOnly)
	}
	w := vol.(vfs.Writable)
	if err := ensureVFSDirs(w, baseRel); err != nil {
		return "", err
	}

	finalName := UniqueFilename(cleanName, func(cand string) bool {
		rel := joinVFSRel(baseRel, cand)
		f, err := vol.Open(rel)
		if err == nil {
			_ = f.Close()
			return true
		}
		return false
	})
	finalRel := joinVFSRel(baseRel, finalName)
	tmpRel := finalRel + ".part"

	f, err := w.Create(tmpRel)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	cw := &progressWriter{dst: io.MultiWriter(f, h), onWrite: onProgress}
	n, copyErr := io.Copy(cw, &ctxLimitReader{ctx: ctx, r: io.LimitReader(r, size)})
	closeErr := f.Close()
	if copyErr != nil {
		_ = w.Remove(tmpRel)
		return "", copyErr
	}
	if closeErr != nil {
		_ = w.Remove(tmpRel)
		return "", closeErr
	}
	if n != size {
		_ = w.Remove(tmpRel)
		return "", fmt.Errorf("gooutside: short file %s (%d of %d bytes)", cleanName, n, size)
	}
	var wantSum [sha256.Size]byte
	if _, err := io.ReadFull(r, wantSum[:]); err != nil {
		_ = w.Remove(tmpRel)
		return "", fmt.Errorf("gooutside: read checksum for %s: %w", cleanName, err)
	}
	if got := h.Sum(nil); string(got) != string(wantSum[:]) {
		_ = w.Remove(tmpRel)
		return "", fmt.Errorf("gooutside: checksum mismatch for %s", cleanName)
	}
	if err := w.Rename(tmpRel, finalRel); err != nil {
		_ = w.Remove(tmpRel)
		return "", err
	}

	volName := strings.TrimSuffix(strings.SplitN(strings.TrimPrefix(inbox, "/"), ":", 2)[0], "/")
	if i := strings.Index(inbox, ":"); i > 0 {
		volName = inbox[:i]
	} else if strings.HasPrefix(inbox, "/") {
		parts := strings.SplitN(strings.TrimPrefix(inbox, "/"), "/", 2)
		if len(parts) > 0 {
			volName = parts[0]
		}
	}
	return volName + ":/" + finalRel, nil
}

func resolveVFSInbox(ctx context.Context, ns *vfs.NS, inbox string) (vfs.Volume, string, error) {
	p := strings.TrimSpace(inbox)
	if p == "" {
		p = DefaultInbox
	}
	v, rel, err := ns.Resolve(ctx, p)
	if err == nil {
		if rel == "." {
			rel = ""
		}
		return v, rel, nil
	}
	// If inbox points to a directory that doesn't exist yet on a valid volume,
	// Resolve still resolves volume + rel. Any error means invalid volume or path.
	return nil, "", err
}

func ensureVFSDirs(w vfs.Writable, rel string) error {
	if rel == "" || rel == "." {
		return nil
	}
	cur := ""
	for _, seg := range strings.Split(rel, "/") {
		if seg == "" || seg == "." {
			continue
		}
		cur = path.Join(cur, seg)
		_ = w.Mkdir(cur)
	}
	return nil
}

func joinVFSRel(baseRel, file string) string {
	if baseRel == "" || baseRel == "." {
		return file
	}
	return path.Join(baseRel, file)
}

type progressWriter struct {
	dst     io.Writer
	onWrite func(int64)
}

func (p *progressWriter) Write(b []byte) (int, error) {
	n, err := p.dst.Write(b)
	if n > 0 && p.onWrite != nil {
		p.onWrite(int64(n))
	}
	return n, err
}

type ctxLimitReader struct {
	ctx context.Context
	r   io.Reader
}

func (c *ctxLimitReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}
