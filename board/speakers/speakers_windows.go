//go:build amd64 || arm64

package speakers

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"runtime"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The choices are those of media/audio/win/audio_low_latency_output_win.cc and
// core_audio_util_win.cc: shared mode in the format that Windows mixes in, a
// thread of the class "Pro Audio" that Windows wakes for each packet, silence
// in the buffer before the start, and the delay by the device's own clock.
// Chromium has 10 ms packets and a buffer of two or so. Go's garbage collector
// can stop this thread, so the buffer is longer here; pictures wait for it.
const (
	bufferLength = 60 * time.Millisecond
	leadIn       = 20 * time.Millisecond  // of silence, before the start
	askDefault   = 500 * time.Millisecond // whether another device is the default now
	wakeWithin   = 2 * time.Second        // else the device has stopped
	reopens      = 3                      // tries, each after twice the wait
)

var (
	classEnumerator  = windows.GUID{Data1: 0xBCDE0395, Data2: 0xE52F, Data3: 0x467C, Data4: [8]byte{0x8E, 0x3D, 0xC4, 0x57, 0x92, 0x91, 0x69, 0x2E}}
	iidEnumerator    = windows.GUID{Data1: 0xA95664D2, Data2: 0x9614, Data3: 0x4F35, Data4: [8]byte{0xA7, 0x46, 0xDE, 0x8D, 0xB6, 0x36, 0x17, 0xE6}}
	iidAudioClient   = windows.GUID{Data1: 0x1CB9AD4C, Data2: 0xDBFA, Data3: 0x4C32, Data4: [8]byte{0xB1, 0x78, 0xC2, 0xF5, 0x68, 0xA7, 0x03, 0xB2}}
	iidRenderClient  = windows.GUID{Data1: 0xF294ACFC, Data2: 0x3146, Data3: 0x4483, Data4: [8]byte{0xA7, 0xBF, 0xAD, 0xDC, 0xA7, 0xC2, 0x60, 0xE2}}
	iidAudioClock    = windows.GUID{Data1: 0xCD63314F, Data2: 0x3FBA, Data3: 0x4A1B, Data4: [8]byte{0x81, 0x2C, 0xEF, 0x96, 0x35, 0x87, 0x28, 0xE7}}
	coCreateInstance = windows.NewLazySystemDLL("ole32.dll").NewProc("CoCreateInstance")
	queryCounter     = windows.NewLazySystemDLL("kernel32.dll").NewProc("QueryPerformanceCounter")
	queryFrequency   = windows.NewLazySystemDLL("kernel32.dll").NewProc("QueryPerformanceFrequency")
	setThreadClass   = windows.NewLazySystemDLL("avrt.dll").NewProc("AvSetMmThreadCharacteristicsW")
	unsetThreadClass = windows.NewLazySystemDLL("avrt.dll").NewProc("AvRevertMmThreadCharacteristics")
)

const (
	clsctxAll = 0x17

	// The places of methods in their interfaces (mmdeviceapi.h, audioclient.h).
	unknownRelease       = 2
	enumeratorGetDefault = 4
	deviceActivate       = 3
	deviceGetID          = 5
	clientInitialize     = 3
	clientGetBufferSize  = 4
	clientGetPadding     = 6
	clientGetMixFormat   = 8
	clientStart          = 10
	clientStop           = 11
	clientSetEvent       = 13
	clientGetService     = 14
	renderGetBuffer      = 3
	renderReleaseBuffer  = 4
	clockGetFrequency    = 3
	clockGetPosition     = 4

	streamEvent     = 0x00040000 // AUDCLNT_STREAMFLAGS_EVENTCALLBACK
	streamNoPersist = 0x00080000 // AUDCLNT_STREAMFLAGS_NOPERSIST
	bufferSilent    = 2          // AUDCLNT_BUFFERFLAGS_SILENT

	noDevice = 0x80070490 // E_NOTFOUND
)

// object is a COM object: it begins with the address of its methods.
type object struct{ methods *[16]uintptr }

// failure is an HRESULT.
type failure struct {
	what string
	code uint32
}

func (f failure) Error() string {
	if f.code == noDevice {
		return "sound: there is no device to play on"
	}
	return fmt.Sprintf("sound: %s: %#x", f.what, f.code)
}

func result(what string, r uintptr) error {
	if int32(r) < 0 {
		return failure{what, uint32(r)}
	}
	return nil
}

// call calls a method. Pointers in args stay where they are until it returns.
//
//go:uintptrescapes
func (o *object) call(what string, method int, args ...uintptr) error {
	r, _, _ := syscall.SyscallN(o.methods[method], append([]uintptr{uintptr(unsafe.Pointer(o))}, args...)...)
	return result(what, r)
}

func (o *object) release() {
	if o != nil {
		_, _, _ = syscall.SyscallN(o.methods[unknownRelease], uintptr(unsafe.Pointer(o)))
	}
}

// Speakers is the computer's default output device.
type Speakers struct {
	Log func(string) // hears which device was opened, and what failed; can be nil

	delay atomic.Int64
	last  atomic.Pointer[string] // what Log heard last
}

// New is the default device. It isn't opened before Play. In a test it is nil:
// no test may be heard.
func New() *Speakers {
	if flag.Lookup("test.v") != nil {
		return nil
	}
	s := &Speakers{}
	s.delay.Store(int64(firstDelay))
	return s
}

// Delay is how long after Play takes a sample it is heard, by the device's
// clock. While Play calls next it is right for that sample.
func (s *Speakers) Delay() time.Duration { return time.Duration(s.delay.Load()) }

func (s *Speakers) log(what string) {
	// The same failure comes again with every try.
	if old := s.last.Swap(&what); s.Log != nil && (old == nil || *old != what) {
		s.Log(what)
	}
}

// Play plays what next returns, Rate samples a second, until it reports false
// or ctx ends. It moves on to another device when that becomes the default.
func (s *Speakers) Play(ctx context.Context, next func() (l, r float64, ok bool)) (err error) {
	// The page goes on without sound, whatever goes wrong here.
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("sound: %v", r)
		}
	}()
	// COM and the priority belong to the thread.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := windows.CoInitializeEx(0, windows.COINIT_MULTITHREADED); err == nil || errors.Is(err, syscall.Errno(windows.S_FALSE)) {
		defer windows.CoUninitialize()
	}
	class, _ := windows.UTF16PtrFromString("Pro Audio")
	var task uint32
	if h, _, _ := setThreadClass.Call(uintptr(unsafe.Pointer(class)), uintptr(unsafe.Pointer(&task))); h != 0 {
		defer func() { _, _, _ = unsetThreadClass.Call(h) }()
	}

	failed, wait := 0, 100*time.Millisecond
	for ctx.Err() == nil {
		played, more, err := s.playOn(ctx, next)
		if err == nil && !more {
			return nil
		}
		if err == nil || played {
			failed, wait = 0, 100*time.Millisecond
		}
		if err == nil {
			continue // on another device
		}
		s.log(err.Error())
		if failed++; failed >= reopens {
			return err
		}
		select {
		case <-ctx.Done():
		case <-time.After(wait):
		}
		wait *= 2
	}
	return nil
}

// stream is an open device.
type stream struct {
	enumerator, device, client, render, clock *object
	event                                     windows.Handle
	format                                    Format
	id                                        string
	size                                      uint32 // of the buffer, in samples
	frequency                                 uint64 // of clock
	written                                   uint64
	started                                   bool
}

func (t *stream) close() {
	if t.started {
		_ = t.client.call("stop", clientStop)
	}
	for _, o := range []*object{t.clock, t.render, t.client, t.device, t.enumerator} {
		o.release()
	}
	if t.event != 0 {
		_ = windows.CloseHandle(t.event)
	}
}

// defaultDevice is what programs' sound goes to now.
func (t *stream) defaultDevice() (dev *object, id string, err error) {
	const render, console = 0, 0 // eRender, eConsole
	if err := t.enumerator.call("the default device", enumeratorGetDefault, render, console, uintptr(unsafe.Pointer(&dev))); err != nil {
		return nil, "", err
	}
	var name *uint16
	if err := dev.call("the device's name", deviceGetID, uintptr(unsafe.Pointer(&name))); err != nil {
		dev.release()
		return nil, "", err
	}
	id = windows.UTF16PtrToString(name)
	windows.CoTaskMemFree(unsafe.Pointer(name))
	return dev, id, nil
}

// find has the default device in t, as far as it gets.
func (t *stream) find() error {
	r, _, _ := coCreateInstance.Call(uintptr(unsafe.Pointer(&classEnumerator)), 0, clsctxAll, uintptr(unsafe.Pointer(&iidEnumerator)), uintptr(unsafe.Pointer(&t.enumerator)))
	if err := result("the list of devices", r); err != nil {
		return err
	}
	var err error
	if t.device, t.id, err = t.defaultDevice(); err != nil {
		return err
	}
	if err := t.device.call("opening the device", deviceActivate, uintptr(unsafe.Pointer(&iidAudioClient)), clsctxAll, 0, uintptr(unsafe.Pointer(&t.client))); err != nil {
		return err
	}
	return nil
}

// mixFormat is the format that Windows mixes in, which is t.format after it. The
// caller frees it.
func (t *stream) mixFormat() (mix *byte, err error) {
	if err := t.client.call("the device's format", clientGetMixFormat, uintptr(unsafe.Pointer(&mix))); err != nil {
		return nil, err
	}
	head := unsafe.Slice(mix, waveHeader)
	more := int(head[16]) | int(head[17])<<8 // cbSize
	if t.format, err = parseFormat(unsafe.Slice(mix, waveHeader+more)); err != nil {
		windows.CoTaskMemFree(unsafe.Pointer(mix))
		return nil, err
	}
	return mix, nil
}

// open fills t, as far as it gets: close it in any case.
func (t *stream) open() error {
	if err := t.find(); err != nil {
		return err
	}
	mix, err := t.mixFormat()
	if err != nil {
		return err
	}
	defer windows.CoTaskMemFree(unsafe.Pointer(mix))
	if err := t.client.call("starting a stream", clientInitialize, 0, streamEvent|streamNoPersist, uintptr(bufferLength/100), 0, uintptr(unsafe.Pointer(mix)), 0); err != nil {
		return err
	}
	if err := t.client.call("the buffer's size", clientGetBufferSize, uintptr(unsafe.Pointer(&t.size))); err != nil {
		return err
	}
	if t.event, err = windows.CreateEvent(nil, 0, 0, nil); err != nil {
		return fmt.Errorf("sound: %w", err)
	}
	if err := t.client.call("the stream's event", clientSetEvent, uintptr(t.event)); err != nil {
		return err
	}
	if err := t.client.call("the stream's buffer", clientGetService, uintptr(unsafe.Pointer(&iidRenderClient)), uintptr(unsafe.Pointer(&t.render))); err != nil {
		return err
	}
	if err := t.client.call("the stream's clock", clientGetService, uintptr(unsafe.Pointer(&iidAudioClock)), uintptr(unsafe.Pointer(&t.clock))); err != nil {
		return err
	}
	if err := t.clock.call("the clock's rate", clockGetFrequency, uintptr(unsafe.Pointer(&t.frequency))); err != nil {
		return err
	}
	if t.size == 0 || t.frequency == 0 {
		return errors.New("sound: the device has no buffer or no clock")
	}
	return nil
}

// give has fill write n samples to the device. If it is nil, they are
// silence.
func (t *stream) give(n uint32, fill func(b []byte)) error {
	var to *byte
	if err := t.render.call("the buffer", renderGetBuffer, uintptr(n), uintptr(unsafe.Pointer(&to))); err != nil {
		return err
	}
	if to == nil {
		return errors.New("sound: the device gave no buffer")
	}
	b, flags := unsafe.Slice(to, int(n)*t.format.frame()), uintptr(0)
	if fill != nil {
		fill(b)
	} else {
		flags = bufferSilent
	}
	if err := t.render.call("giving sound", renderReleaseBuffer, uintptr(n), flags); err != nil {
		return err
	}
	t.written += uint64(n)
	return nil
}

// counter is the computer's, in 100 ns, which is what GetPosition compares with.
func counter() uint64 {
	var n, perSecond int64
	_, _, _ = queryFrequency.Call(uintptr(unsafe.Pointer(&perSecond)))
	_, _, _ = queryCounter.Call(uintptr(unsafe.Pointer(&n)))
	if perSecond <= 0 {
		return 0
	}
	return uint64(n/perSecond*1e7 + n%perSecond*1e7/perSecond)
}

// ahead is how long until a sample that is given now is heard.
func (t *stream) ahead() (time.Duration, error) {
	var position, then uint64
	if err := t.clock.call("the clock", clockGetPosition, uintptr(unsafe.Pointer(&position)), uintptr(unsafe.Pointer(&then))); err != nil {
		return 0, err
	}
	return ahead(t.written, t.format.Rate, position, t.frequency, then, counter()), nil
}

// playOn plays on the device that is the default now, until that changes
// (more), the sound ends or the device fails. played: it had sound.
func (s *Speakers) playOn(ctx context.Context, next func() (l, r float64, ok bool)) (played, more bool, err error) {
	t := &stream{}
	defer t.close()
	if err := t.open(); err != nil {
		return false, true, err
	}
	s.log(fmt.Sprintf("sound: playing, %v, a buffer of %d samples", t.format, t.size))
	if err := t.give(min(t.size, uint32(t.format.Rate)*uint32(leadIn/time.Millisecond)/1000), nil); err != nil {
		return false, true, err
	}
	if err := t.client.call("start", clientStart); err != nil {
		return false, true, err
	}
	t.started = true

	from, frame, asked := newResampler(t.format.Rate, next), t.format.frame(), time.Now()
	for ctx.Err() == nil {
		switch r, err := windows.WaitForSingleObject(t.event, uint32(wakeWithin/time.Millisecond)); {
		case err != nil:
			return played, true, fmt.Errorf("sound: %w", err)
		case r != windows.WAIT_OBJECT_0:
			return played, true, errors.New("sound: the device stopped")
		}
		if ctx.Err() != nil {
			break
		}
		if time.Since(asked) >= askDefault {
			asked = time.Now()
			dev, id, err := t.defaultDevice()
			if err != nil {
				return played, true, err
			}
			dev.release()
			if id != t.id {
				return played, true, nil
			}
		}
		var queued uint32
		if err := t.client.call("the buffer's rest", clientGetPadding, uintptr(unsafe.Pointer(&queued))); err != nil {
			return played, true, err
		}
		if queued >= t.size {
			continue
		}
		delay, err := t.ahead()
		if err != nil {
			return played, true, err
		}
		ended := false
		err = t.give(t.size-queued, func(b []byte) {
			for i := 0; i*frame < len(b); i++ {
				if i%64 == 0 {
					s.delay.Store(int64(delay + time.Duration(i)*time.Second/time.Duration(t.format.Rate)))
				}
				l, r, ok := from.sample()
				if !ok {
					clear(b[i*frame:])
					ended = true
					return
				}
				t.format.write(b[i*frame:(i+1)*frame], l, r)
			}
		})
		if err != nil {
			return played, true, err
		}
		if played = true; ended {
			// What is in the buffer is still to be heard.
			select {
			case <-ctx.Done():
			case <-time.After(s.Delay()):
			}
			return true, false, nil
		}
	}
	return played, false, nil
}

// DeviceRate is how many samples a second the default device takes; without a
// device it is what Chromium has then. It makes no sound.
func DeviceRate() (rate int) {
	rate = 44100 // AudioParameters::UnavailableDeviceParams and what blink makes of it
	done := make(chan int, 1)
	go func() {
		defer func() { _ = recover(); done <- rate }()
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		if err := windows.CoInitializeEx(0, windows.COINIT_MULTITHREADED); err == nil || errors.Is(err, syscall.Errno(windows.S_FALSE)) {
			defer windows.CoUninitialize()
		}
		t := &stream{}
		defer t.close()
		if t.find() == nil {
			mix, err := t.mixFormat()
			if err == nil {
				windows.CoTaskMemFree(unsafe.Pointer(mix))
				rate = t.format.Rate
			}
		}
	}()
	return <-done
}
