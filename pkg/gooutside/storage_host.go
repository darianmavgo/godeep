//go:build !godeep

package gooutside

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"godeep/fs/hostdir"
)

func isHostOSPath(p string) bool {
	p = strings.TrimSpace(p)
	if p == "" {
		return false
	}
	if strings.HasPrefix(p, `\\`) {
		return true
	}
	// Windows drive letter path like C:\... or C:/... (2nd char is :, 3rd is \ or /).
	if len(p) >= 3 && p[1] == ':' && (p[2] == '\\' || p[2] == '/') {
		c := p[0]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') {
			return true
		}
	}
	// On Unix/macOS, absolute POSIX path that is NOT a known GoDeep VFS root (/ram, /proc, /sys, /host, /GODEEPDATA, /win)
	if strings.HasPrefix(p, "/") && filepath.Separator == '/' {
		low := strings.ToLower(p)
		for _, vfsRoot := range []string{"/ram/", "/proc/", "/sys/", "/host/", "/godeepdata/", "/win/"} {
			if strings.HasPrefix(low, vfsRoot) || low == strings.TrimSuffix(vfsRoot, "/") {
				return false
			}
		}
		return true
	}
	return false
}

func openHostSendSource(rawPath string) (sendSource, error) {
	info, err := os.Stat(rawPath)
	if err != nil {
		return sendSource{}, err
	}
	if info.IsDir() {
		return sendSource{}, fmt.Errorf("%s: is a directory", rawPath)
	}
	base, err := SanitizeFilename(filepath.Base(rawPath))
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
			return os.Open(rawPath)
		},
	}, nil
}

func saveIncomingHostFile(ctx context.Context, inbox, cleanName string, size int64, r io.Reader, onProgress func(int64)) (string, error) {
	if err := os.MkdirAll(inbox, 0o755); err != nil {
		return "", err
	}
	finalName := UniqueFilename(cleanName, func(cand string) bool {
		_, err := os.Stat(filepath.Join(inbox, cand))
		return err == nil
	})
	finalPath := filepath.Join(inbox, finalName)
	tmpPath := finalPath + ".part"

	f, err := os.Create(tmpPath)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	cw := &progressWriter{dst: io.MultiWriter(f, h), onWrite: onProgress}
	n, copyErr := io.Copy(cw, &ctxLimitReader{ctx: ctx, r: io.LimitReader(r, size)})
	closeErr := f.Close()
	if copyErr != nil {
		_ = os.Remove(tmpPath)
		return "", copyErr
	}
	if closeErr != nil {
		_ = os.Remove(tmpPath)
		return "", closeErr
	}
	if n != size {
		_ = os.Remove(tmpPath)
		return "", fmt.Errorf("gooutside: short file %s (%d of %d bytes)", cleanName, n, size)
	}
	var wantSum [sha256.Size]byte
	if _, err := io.ReadFull(r, wantSum[:]); err != nil {
		_ = os.Remove(tmpPath)
		return "", fmt.Errorf("gooutside: read checksum for %s: %w", cleanName, err)
	}
	if got := h.Sum(nil); string(got) != string(wantSum[:]) {
		_ = os.Remove(tmpPath)
		return "", fmt.Errorf("gooutside: checksum mismatch for %s", cleanName)
	}
	if err := os.Rename(tmpPath, finalPath); err != nil {
		_ = os.Remove(tmpPath)
		return "", err
	}
	return finalPath, nil
}

// ResolveInboxHostPath translates a GoDeep inbox path (such as GODEEPDATA:/goshare,
// host:/screens, or an OS path) into a host filesystem directory path when hosted.
func ResolveInboxHostPath(inbox string) string {
	p := strings.TrimSpace(inbox)
	if p == "" {
		p = DefaultInbox
	}
	if isHostOSPath(p) {
		return filepath.Clean(p)
	}
	if strings.HasPrefix(strings.ToUpper(p), "GODEEPDATA:") {
		rel := strings.TrimLeft(p[len("GODEEPDATA:"):], "/\\")
		base := hostdir.UserData()
		if base == "" {
			return ""
		}
		if rel == "" {
			return base
		}
		return filepath.Join(base, filepath.FromSlash(rel))
	}
	if strings.HasPrefix(strings.ToLower(p), "host:") {
		rel := strings.TrimLeft(p[len("host:"):], "/\\")
		base := os.Getenv("GODEEP_HOST_DIR")
		if base == "" {
			base, _ = os.Getwd()
		}
		if base == "" {
			return ""
		}
		if rel == "" {
			return base
		}
		return filepath.Join(base, filepath.FromSlash(rel))
	}
	return ""
}
