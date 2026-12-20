//go:build godeep && arm64

package libc // import "modernc.org/libc"

import (
	"math"
	"math/bits"
	"os"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"modernc.org/libc/errno"
	"modernc.org/libc/stdio"
	"modernc.org/libc/sys/types"
	ctime "modernc.org/libc/time"
	"modernc.org/libc/unistd"
)

type (
	long         = int64
	ulong        = uint64
	size_t       = uint64
	wchar_t      = int32
	syscallErrno = syscall.Errno
	Tsize_t      = uint64
	Tssize_t     = int64
	Toff_t       = int64
	Ttime_t      = int64
	Tclockid_t   = int32
	Tpid_t       = int32
	Tmode_t      = uint32
	Tuid_t       = uint32
	Tgid_t       = uint32
	Tnfds_t      = uint64
)

func Xabort(t *TLS)                   { panic("libc: abort") }
func Xfabsl(t *TLS, x float64) float64 { return math.Abs(x) }
func Xrint(t *TLS, x float64) float64  { return math.RoundToEven(x) }
func Xscalbn(t *TLS, x float64, n int32) float64 {
	return math.Ldexp(x, int(n))
}
func Xfprintf(t *TLS, stream, format, args uintptr) int32 {
	b := printf(format, args)
	if gf := lookupFile(stream); gf != nil {
		n, _ := fwrite(gf.fd, b)
		return int32(n)
	}
	return int32(len(b))
}
func Xmmap(t *TLS, addr uintptr, length types.Size_t, prot, flags, fd int32, offset types.Off_t) uintptr {
	p := Xcalloc(t, 1, length)
	if p == 0 {
		return ^uintptr(0)
	}
	return p
}
func Xmunmap(t *TLS, addr uintptr, length types.Size_t) int32 {
	if addr != 0 {
		Xfree(t, addr)
	}
	return 0
}
func Xfopen64(t *TLS, pathname, mode uintptr) uintptr {
	t.setErrno(errno.ENOENT)
	return 0
}
func tmSetZone(tm *ctime.Tm, name string, off int) {
	tm.Ftm_gmtoff = int64(off)
}
func X__ccgo_getMutexType(t *TLS, m uintptr) int32                { return 0 }
func X__ccgo_pthreadAttrGetDetachState(t *TLS, a uintptr) int32   { return 0 }
func X__ccgo_pthreadMutexattrGettype(t *TLS, a uintptr) int32     { return 0 }

type godeepFile struct {
	fd    int32
	eof   bool
	err   bool
	mu    sync.Mutex
	unget []byte
}

var (
	godeepFilesMu sync.Mutex
	godeepFiles   = map[uintptr]*godeepFile{}
	godeepNextPtr uintptr = 0x1000
)

func newFile(t *TLS, fd int32) uintptr {
	p := Xcalloc(t, 1, types.Size_t(unsafe.Sizeof(stdio.FILE{})))
	if p == 0 {
		godeepFilesMu.Lock()
		p = godeepNextPtr
		godeepNextPtr += 256
		godeepFilesMu.Unlock()
	}
	godeepFilesMu.Lock()
	godeepFiles[p] = &godeepFile{fd: fd}
	godeepFilesMu.Unlock()
	return p
}

func lookupFile(p uintptr) *godeepFile {
	godeepFilesMu.Lock()
	f := godeepFiles[p]
	godeepFilesMu.Unlock()
	return f
}

func fwrite(fd int32, b []byte) (int, error) {
	switch fd {
	case unistd.STDOUT_FILENO:
		return os.Stdout.Write(b)
	case unistd.STDERR_FILENO:
		return os.Stderr.Write(b)
	default:
		return len(b), nil
	}
}

func Xclearerr(t *TLS, f uintptr) {
	if gf := lookupFile(f); gf != nil {
		gf.mu.Lock()
		gf.eof = false
		gf.err = false
		gf.mu.Unlock()
	}
}

func Xfeof(t *TLS, f uintptr) int32 {
	if gf := lookupFile(f); gf != nil {
		gf.mu.Lock()
		defer gf.mu.Unlock()
		return BoolInt32(gf.eof)
	}
	return 1
}

func Xferror(t *TLS, f uintptr) int32 {
	if gf := lookupFile(f); gf != nil {
		gf.mu.Lock()
		defer gf.mu.Unlock()
		return BoolInt32(gf.err)
	}
	return 0
}

func Xfflush(t *TLS, f uintptr) int32 { return 0 }
func Xsetvbuf(t *TLS, f, buf uintptr, mode int32, size types.Size_t) int32 {
	return 0
}

func Xfputc(t *TLS, c int32, f uintptr) int32 {
	if gf := lookupFile(f); gf != nil {
		_, _ = fwrite(gf.fd, []byte{byte(c)})
	}
	return c & 0xff
}

func Xfputs(t *TLS, s, f uintptr) int32 {
	if gf := lookupFile(f); gf != nil && s != 0 {
		_, _ = fwrite(gf.fd, []byte(GoString(s)))
	}
	return 0
}

func Xfwrite(t *TLS, ptr uintptr, size, nmemb types.Size_t, f uintptr) types.Size_t {
	n := size * nmemb
	if n == 0 {
		return 0
	}
	if gf := lookupFile(f); gf != nil && ptr != 0 {
		_, _ = fwrite(gf.fd, unsafe.Slice((*byte)(unsafe.Pointer(ptr)), n))
	}
	return nmemb
}

func Xfread(t *TLS, ptr uintptr, size, nmemb types.Size_t, f uintptr) types.Size_t {
	if gf := lookupFile(f); gf != nil {
		gf.mu.Lock()
		gf.eof = true
		gf.mu.Unlock()
	}
	return 0
}

func Xfgetc(t *TLS, f uintptr) int32 {
	if gf := lookupFile(f); gf != nil {
		gf.mu.Lock()
		defer gf.mu.Unlock()
		if len(gf.unget) > 0 {
			b := gf.unget[len(gf.unget)-1]
			gf.unget = gf.unget[:len(gf.unget)-1]
			return int32(b)
		}
		gf.eof = true
	}
	return -1
}

func Xungetc(t *TLS, c int32, f uintptr) int32 {
	if c == -1 {
		return -1
	}
	if gf := lookupFile(f); gf != nil {
		gf.mu.Lock()
		gf.unget = append(gf.unget, byte(c))
		gf.eof = false
		gf.mu.Unlock()
		return c & 0xff
	}
	return -1
}

func Xfclose(t *TLS, f uintptr) int32 {
	godeepFilesMu.Lock()
	delete(godeepFiles, f)
	godeepFilesMu.Unlock()
	return 0
}

func Xfdopen(t *TLS, fd int32, mode uintptr) uintptr {
	return newFile(t, fd)
}

func Xfileno(t *TLS, f uintptr) int32 {
	if gf := lookupFile(f); gf != nil {
		return gf.fd
	}
	return -1
}

func Xwrite(t *TLS, fd int32, buf uintptr, count types.Size_t) types.Ssize_t {
	if count == 0 || buf == 0 {
		return 0
	}
	n, err := fwrite(fd, unsafe.Slice((*byte)(unsafe.Pointer(buf)), count))
	if err != nil {
		t.setErrno(errno.EIO)
		return -1
	}
	return types.Ssize_t(n)
}

func Xread(t *TLS, fd int32, buf uintptr, count types.Size_t) types.Ssize_t { return 0 }
func Xclose(t *TLS, fd int32) int32                                        { return 0 }
func Xgetpid(t *TLS) Tpid_t                                                { return 1 }

func Xclock_gettime(t *TLS, clkID int32, tp uintptr) int32 {
	if tp == 0 {
		t.setErrno(errno.EFAULT)
		return -1
	}
	now := time.Now()
	ts := (*ctime.Timespec)(unsafe.Pointer(tp))
	ts.Ftv_sec = now.Unix()
	ts.Ftv_nsec = int64(now.Nanosecond())
	return 0
}

type godeepTimeval struct {
	Ftv_sec  int64
	Ftv_usec int64
}

func Xgettimeofday(t *TLS, tv, tz uintptr) int32 {
	if tv != 0 {
		now := time.Now()
		p := (*godeepTimeval)(unsafe.Pointer(tv))
		p.Ftv_sec = now.Unix()
		p.Ftv_usec = int64(now.Nanosecond() / 1000)
	}
	return 0
}

func X__builtin_ctz(t *TLS, n uint32) int32 {
	return int32(bits.TrailingZeros32(n))
}

func Xputchar(t *TLS, c int32) int32 {
	_, _ = os.Stdout.Write([]byte{byte(c)})
	return c & 0xff
}

func Xlocaltime_r(t *TLS, timep, result uintptr) uintptr {
	if timep == 0 || result == 0 {
		return 0
	}
	sec := *(*int64)(unsafe.Pointer(timep))
	gt := time.Unix(sec, 0).Local()
	tm := (*ctime.Tm)(unsafe.Pointer(result))
	tm.Ftm_sec = int32(gt.Second())
	tm.Ftm_min = int32(gt.Minute())
	tm.Ftm_hour = int32(gt.Hour())
	tm.Ftm_mday = int32(gt.Day())
	tm.Ftm_mon = int32(gt.Month() - 1)
	tm.Ftm_year = int32(gt.Year() - 1900)
	tm.Ftm_wday = int32(gt.Weekday())
	tm.Ftm_yday = int32(gt.YearDay() - 1)
	_, off := gt.Zone()
	tm.Ftm_gmtoff = int64(off)
	return result
}

func Xnanosleep(t *TLS, req, rem uintptr) int32 {
	if req != 0 {
		ts := (*ctime.Timespec)(unsafe.Pointer(req))
		d := time.Duration(ts.Ftv_sec)*time.Second + time.Duration(ts.Ftv_nsec)*time.Nanosecond
		if d > 0 {
			time.Sleep(d)
		}
	}
	return 0
}

func Xstrdup(t *TLS, s uintptr) uintptr {
	if s == 0 {
		return 0
	}
	str := GoString(s)
	p := Xmalloc(t, types.Size_t(len(str)+1))
	if p == 0 {
		return 0
	}
	dst := unsafe.Slice((*byte)(unsafe.Pointer(p)), len(str)+1)
	copy(dst, str)
	dst[len(str)] = 0
	return p
}

var (
	godeepStrerrMu sync.Mutex
	godeepStrerrs  = map[int32]uintptr{}
)

func Xstrerror(t *TLS, e int32) uintptr {
	godeepStrerrMu.Lock()
	defer godeepStrerrMu.Unlock()
	if p, ok := godeepStrerrs[e]; ok {
		return p
	}
	p, err := CString(syscall.Errno(e).Error())
	if err != nil {
		return 0
	}
	godeepStrerrs[e] = p
	return p
}

func Xstrspn(t *TLS, s, accept uintptr) Tsize_t {
	if s == 0 || accept == 0 {
		return 0
	}
	str := GoString(s)
	acc := GoString(accept)
	var n Tsize_t
	for i := 0; i < len(str); i++ {
		if strings.IndexByte(acc, str[i]) < 0 {
			break
		}
		n++
	}
	return n
}

func Xsetenv(t *TLS, name, value uintptr, overwrite int32) int32 {
	if name == 0 || value == 0 {
		t.setErrno(errno.EINVAL)
		return -1
	}
	k := GoString(name)
	if overwrite == 0 {
		if _, ok := os.LookupEnv(k); ok {
			return 0
		}
	}
	if err := os.Setenv(k, GoString(value)); err != nil {
		t.setErrno(errno.EINVAL)
		return -1
	}
	return 0
}

func Xunsetenv(t *TLS, name uintptr) int32 {
	if name == 0 {
		t.setErrno(errno.EINVAL)
		return -1
	}
	_ = os.Unsetenv(GoString(name))
	return 0
}

func Xgetcwd(t *TLS, buf uintptr, size Tsize_t) uintptr {
	wd, err := os.Getwd()
	if err != nil || buf == 0 || size == 0 || Tsize_t(len(wd)+1) > size {
		t.setErrno(errno.ERANGE)
		return 0
	}
	dst := unsafe.Slice((*byte)(unsafe.Pointer(buf)), len(wd)+1)
	copy(dst, wd)
	dst[len(wd)] = 0
	return buf
}

func Xsysconf(t *TLS, name int32) int64 {
	switch name {
	case unistd.X_SC_PAGESIZE:
		return 4096
	case unistd.X_SC_CLK_TCK:
		return 100
	default:
		return -1
	}
}

func Xpthread_attr_setdetachstate(t *TLS, a uintptr, state int32) int32 { return 0 }
func Xsignal(t *TLS, signum int32, handler uintptr) uintptr            { return 0 }

// POSIX process/filesystem/dlopen calls from quickjs-libc.c (not used by web JS).
func Xchdir(t *TLS, path uintptr) int32                                 { t.setErrno(errno.ENOSYS); return -1 }
func Xclosedir(t *TLS, dir uintptr) int32                               { return 0 }
func Xdlclose(t *TLS, handle uintptr) int32                             { return 0 }
func Xdlopen(t *TLS, filename uintptr, flags int32) uintptr             { return 0 }
func Xdlsym(t *TLS, handle, symbol uintptr) uintptr                     { return 0 }
func Xdup(t *TLS, fd int32) int32                                       { t.setErrno(errno.ENOSYS); return -1 }
func Xdup2(t *TLS, old, new1 int32) int32                               { t.setErrno(errno.ENOSYS); return -1 }
func Xexecve(t *TLS, path, argv, envp uintptr) int32                    { t.setErrno(errno.ENOSYS); return -1 }
func Xfork(t *TLS) int32                                                { t.setErrno(errno.ENOSYS); return -1 }
func Xfseek(t *TLS, f uintptr, off int64, whence int32) int32           { t.setErrno(errno.ESPIPE); return -1 }
func Xfseeko(t *TLS, f uintptr, off Toff_t, whence int32) int32         { t.setErrno(errno.ESPIPE); return -1 }
func Xftell(t *TLS, f uintptr) int64                                    { t.setErrno(errno.ESPIPE); return -1 }
func Xftello(t *TLS, f uintptr) Toff_t                                  { t.setErrno(errno.ESPIPE); return -1 }
func Xioctl(t *TLS, fd, req int32, va uintptr) int32                    { t.setErrno(errno.ENOSYS); return -1 }
func Xkill(t *TLS, pid Tpid_t, sig int32) int32                         { t.setErrno(errno.ENOSYS); return -1 }
func Xlseek(t *TLS, fd int32, offset Toff_t, whence int32) Toff_t       { t.setErrno(errno.ESPIPE); return -1 }
func Xlstat(t *TLS, path, buf uintptr) int32                            { t.setErrno(errno.ENOENT); return -1 }
func Xmkdir(t *TLS, path uintptr, mode Tmode_t) int32                   { t.setErrno(errno.ENOSYS); return -1 }
func Xopen(t *TLS, filename uintptr, flags int32, va uintptr) int32     { t.setErrno(errno.ENOENT); return -1 }
func Xopendir(t *TLS, name uintptr) uintptr                             { t.setErrno(errno.ENOENT); return 0 }
func Xpclose(t *TLS, f uintptr) int32                                   { return -1 }
func Xpipe(t *TLS, fd uintptr) int32                                    { t.setErrno(errno.ENOSYS); return -1 }
func Xpoll(t *TLS, fds uintptr, n Tnfds_t, timeout int32) int32         { return 0 }
func Xpopen(t *TLS, command, mode uintptr) uintptr                      { t.setErrno(errno.ENOSYS); return 0 }
func Xreaddir(t *TLS, dir uintptr) uintptr                              { return 0 }
func Xreadlink(t *TLS, path, buf uintptr, bufsize Tsize_t) Tssize_t     { t.setErrno(errno.ENOSYS); return -1 }
func Xrealpath(t *TLS, filename, resolved uintptr) uintptr              { t.setErrno(errno.ENOENT); return 0 }
func Xremove(t *TLS, path uintptr) int32                                { t.setErrno(errno.ENOSYS); return -1 }
func Xrename(t *TLS, old, new1 uintptr) int32                           { t.setErrno(errno.ENOSYS); return -1 }
func Xsetgid(t *TLS, gid Tgid_t) int32                                  { t.setErrno(errno.ENOSYS); return -1 }
func Xsetuid(t *TLS, uid Tuid_t) int32                                  { t.setErrno(errno.ENOSYS); return -1 }
func Xstat(t *TLS, path, buf uintptr) int32                             { t.setErrno(errno.ENOENT); return -1 }
func Xsymlink(t *TLS, existing, new1 uintptr) int32                     { t.setErrno(errno.ENOSYS); return -1 }
func Xtcgetattr(t *TLS, fd int32, tio uintptr) int32                    { t.setErrno(errno.ENOTTY); return -1 }
func Xtcsetattr(t *TLS, fd, act int32, tio uintptr) int32               { t.setErrno(errno.ENOTTY); return -1 }
func Xtmpfile(t *TLS) uintptr                                           { t.setErrno(errno.ENOSYS); return 0 }
func Xutimes(t *TLS, path, times uintptr) int32                         { t.setErrno(errno.ENOSYS); return -1 }
func Xwaitpid(t *TLS, pid Tpid_t, status uintptr, options int32) Tpid_t { t.setErrno(errno.ECHILD); return -1 }
