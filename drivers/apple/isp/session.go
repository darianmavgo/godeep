package isp

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"time"

	"godeep/drivers/apple/dart"
	"godeep/kernel/dma"
)

// Timeouts match Asahi's CISP_TIMEOUT (3s) and a slightly longer wait for
// the first rendered buffer. Report rings are polled: the AIC line stays
// masked, and a non-zero mbox status is acknowledged here so the block
// does not sit waiting for an interrupt service routine.
const (
	cmdTimeout   = 3 * time.Second
	frameTimeout = 5 * time.Second
	linger       = time.Second // the camera stays on after its last client
	captureSlots = 8

	mboxIRQStatus = 0x00
	mbox2Doorbell = 0x00
	mbox2Ack      = 0x0c
)

type ipcChan struct {
	Channel
	mem    []byte
	cursor int
}

func (ch *ipcChan) advance() {
	if ch.Num <= 1 || ch.cursor >= int(ch.Num)-1 {
		ch.cursor = 0
		return
	}
	ch.cursor++
}

type smSurf struct {
	buf *dma.Buffer
	typ uint64
}

type metaSlot struct {
	buf       *dma.Buffer
	submitted bool
}

type frameSlot struct {
	buf                 *dma.Buffer
	w, h, stride, ySize int
	submitted, returned bool
}

func (b *booter) bind(chans []Channel) error {
	b.byName = make(map[string]*ipcChan, len(chans))
	for _, ch := range chans {
		if ch.Src >= 32 {
			return fmt.Errorf("isp: channel %s source %d", ch.Name, ch.Src)
		}
		if ch.IOVA%8 != 0 {
			return fmt.Errorf("isp: channel %s bus %#x is not 8-byte aligned", ch.Name, ch.IOVA)
		}
		mem, err := b.translate(ch.IOVA, int(ch.Num)*messageSize)
		if err != nil {
			return fmt.Errorf("isp: channel %s: %w", ch.Name, err)
		}
		ic := &ipcChan{Channel: ch, mem: mem}
		b.byName[ch.Name] = ic
	}
	for _, name := range []string{"IO", "BUF_H2T", "BUF_T2H", "SHAREDMALLOC", "TERMINAL"} {
		if b.byName[name] == nil {
			b.log("firmware did not offer %s", name)
		}
	}
	return nil
}

// serve owns the running firmware: it answers its requests and passes frames
// to the client, cl (nil: none yet) or the next ones. It returns when a
// capture is over, and the block can be turned off.
func (b *booter) serve(ctx context.Context, cl *client) error {
	if b.mbox2 != nil {
		b.mbox.Write32(MBOX_IRQ_ENABLE, 0xf)
	}
	tick := time.NewTicker(2 * time.Millisecond)
	defer tick.Stop()
	var last time.Time // a frame came, or the last client went
	end := func(err error) {
		if cl != nil {
			if cl.missed > 0 {
				b.log("the program missed %d frames", cl.missed)
			}
			cl.ended <- err
		}
		cl, b.want, last = nil, false, time.Now()
	}
	for {
		if cl != nil && !b.want {
			b.want, b.ready, last = true, nil, time.Now()
			if !b.streaming {
				if err := b.start(cl.ctx); err != nil {
					b.cam.setStatus(err.Error())
					end(err)
					return err
				}
				last = time.Now()
			}
		}
		var gone <-chan struct{}
		reqs := b.cam.reqs
		if cl != nil {
			gone, reqs = cl.ctx.Done(), nil
		}
		select {
		case <-ctx.Done():
			end(ctx.Err())
			return b.stop()
		case cl = <-reqs:
		case <-gone:
			end(nil)
		case <-tick.C:
			b.serviceReports()
			if !b.streaming {
				continue
			}
			for _, fr := range b.ready {
				if cl == nil { // rendered just before it went
					break
				}
				last = time.Now()
				select {
				case cl.frames <- fr:
				default:
					cl.missed++
				}
			}
			b.ready = nil
			if err := b.submit(ctx); err != nil {
				end(err)
				return errors.Join(err, b.stop())
			}
			switch quiet := time.Since(last); {
			case cl != nil && quiet > frameTimeout:
				err := fmt.Errorf("isp: no rendered frame within %s", frameTimeout)
				end(err)
				return errors.Join(err, b.stop())
			case cl == nil && quiet > linger:
				return b.stop()
			}
		}
	}
}

// start configures the sensor and the pipeline and starts the capture.
func (b *booter) start(ctx context.Context) error {
	if err := b.ensureCP(ctx); err != nil {
		return err
	}
	if err := b.configure(ctx); err != nil {
		return err
	}
	if err := b.allocCapture(); err != nil {
		return err
	}
	if err := b.submit(ctx); err != nil {
		return err
	}
	if _, err := b.command(ctx, "ch-start", cmdOpChan(opChStart, 0, 0xc), false); err != nil {
		return err
	}
	b.streaming = true
	b.cam.setStatus(fmt.Sprintf("on, %dx%d", b.preset.OutW, b.preset.OutH))
	return nil
}

// stop ends the capture and suspends the firmware (apple_isp_stop_capture,
// isp_stop_command_processor). Whatever fails here, taking the block's power
// comes next.
func (b *booter) stop() error {
	if !b.streaming {
		return nil
	}
	b.streaming = false
	ctx := context.Background() // each step has its time limit
	var errs []error
	for _, s := range []struct {
		name string
		in   []byte
	}{
		{"ch-stop", cmdOpChan(opChStop, 0, 0xc)},
		{"buffer-return", cmdOpChan(opChBufferReturn, 0, 0xc)},
	} {
		if _, err := b.command(ctx, s.name, s.in, false); err != nil {
			errs = append(errs, err)
		}
	}
	b.gpio.Write32(GPIO_0, magicGo)
	if _, err := b.command(ctx, "suspend", cmdOp(opSuspend), false); err != nil {
		errs = append(errs, err)
	} else if err := wait(ctx, b.gpio, GPIO_0, magicReady, "suspend"); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

func (b *booter) ensureCP(ctx context.Context) error {
	if b.cpStarted {
		return nil
	}
	if !b.c.HasHW {
		return fmt.Errorf("isp: no command-processor constants for this compatible")
	}
	if b.byName["IO"] == nil {
		return fmt.Errorf("isp: firmware offered no IO channel")
	}
	if b.mbox2 == nil {
		return fmt.Errorf("isp: no mbox2 doorbell")
	}
	hw := b.c.HW
	if _, err := b.command(ctx, "print-enable", cmdOpU32(opPrintEnable, 1, 0xc), true); err != nil {
		return err
	}
	if _, err := b.command(ctx, "pmu-base", cmdPMU(hw.PMU), false); err != nil {
		return err
	}
	if hw.DSIDCount != 1 {
		return fmt.Errorf("isp: %s has %d DSID windows; only the single-window command is ported", hw.Name, hw.DSIDCount)
	}
	if _, err := b.command(ctx, "dsid", cmdDSID(hw.DSIDBase[0], hw.DSIDRange[0]), false); err != nil {
		return err
	}
	if hw.ClockScratch != 0 {
		if _, err := b.command(ctx, "pmp", cmdPMP(hw), false); err != nil {
			return err
		}
	}
	if _, err := b.command(ctx, "start", cmdOpU32(opStart, 0, 0xc), false); err != nil {
		return err
	}
	b.cpStarted = true
	b.cam.setStatus("command processor started, capture idle")
	b.log("command processor started (%s)", hw.Name)
	return nil
}

// calibrate asks which sensor it is and loads its setfile into the data
// surface, as Asahi does before configuring a capture. Without it the
// camera works, uncalibrated.
func (b *booter) calibrate(ctx context.Context) error {
	out, err := b.command(ctx, "info", cmdInfo(0), true)
	if err != nil {
		return err
	}
	version, serial, ok := sensorInfo(out)
	if !ok {
		return fmt.Errorf("short sensor info")
	}
	sub, err := fs.Sub(fwFS, "fw")
	if err != nil {
		return err
	}
	name, file, err := setfileFor(sub, version)
	if err != nil {
		return fmt.Errorf("sensor %#x (%s): %w", version, serial, err)
	}
	if file == nil {
		return fmt.Errorf("sensor %#x (%s): its setfile is not in the image (drivers/apple/isp/fw/README.md)", version, serial)
	}
	if b.data == nil || len(file) > len(b.data.Bytes) {
		return fmt.Errorf("setfile %s is %d bytes, the data surface less", name, len(file))
	}
	copy(b.data.Bytes, file)
	if _, err := b.command(ctx, "setfile", cmdSetFile(0, b.data.Bus, uint32(len(file))), false); err != nil {
		return err
	}
	b.log("sensor %#x (%s): calibration %s loaded (%d bytes)", version, serial, name, len(file))
	b.cam.calibrated.Store(true)
	return nil
}

func (b *booter) configure(ctx context.Context) error {
	p, ok := pickPreview(b.c.Presets)
	if !ok {
		return fmt.Errorf("isp: no sensor-presets in the device tree")
	}
	if p.OutW%2 != 0 || p.OutH%2 != 0 {
		return fmt.Errorf("isp: preset %d output %dx%d is not even", p.Index, p.OutW, p.OutH)
	}
	b.preset = p
	b.log("preview config %d output %dx%d crop %d,%d %dx%d", p.Index, p.OutW, p.OutH, p.CropX, p.CropY, p.CropW, p.CropH)
	b.cam.calibrated.Store(false)
	if b.cam.noCal.Load() {
		b.log("calibration left out on purpose")
	} else if err := b.calibrate(ctx); err != nil {
		b.log("no calibration: %v; continuing without it", err)
	}
	stride := (p.OutW + 63) &^ 63
	steps := []struct {
		name string
		in   []byte
		back bool
	}{
		{"flicker", cmdOpU32(opFlicker, 0, 0xc), true},
		{"sbs", cmdOpChanU32(opChSBS, 0, 1, 0x10), false},
		{"config-select", cmdOpChanU32(opChConfigSelect, 0, p.Index, 0x10), false},
		{"recycle-mode", cmdOpChanU32(opChRecycleMode, 0, recycleEmpty, 0x10), false},
		{"recycle-start", cmdOpChan(opChRecycleStart, 0, 0xc), false},
		{"crop", cmdCrop(0, p), false},
		{"output", cmdOutput(0, p.OutW, p.OutH, stride, stride), false},
		{"preview", cmdOpChanU32(opChPreview, 0, 1, 0x10), false},
		{"cnr", cmdOpChan(opChCNR, 0, 0xc), false},
		{"mbnr", cmdMBNR(0), false},
		{"ae-scene", cmdAEScene(0), true},
		{"ae-meter", cmdOpChanU32(opAEMeter, 0, 3, 0x10), false},
		{"ae-stability", cmdOpChanU32(opChAEStable, 0, 32, 0x10), false},
		{"ae-to-stable", cmdOpChanU32(opChAEToStable, 0, 20, 0x10), false},
		{"sif-format", cmdSIF(0), false},
		{"ae-rate-max", cmdOpChanU32(opChAERateMax, 0, frameRateMax, 0x10), false},
		{"ae-rate-min", cmdOpChanU32(opChAERateMin, 0, frameRateMin, 0x10), false},
		{"temporal-start", cmdTemporal(0, b.c.Temporal), false},
		{"motion-start", cmdOpChan(opMotionStart, 0, 0xc), false},
		{"temporal-enable", cmdOpChan(opTemporalEnable, 0, 0xc), false},
		{"pool-meta", cmdPool(0, poolMeta, maxPoolBuffers, b.c.HW.MetaSize), true},
		{"pool-meta-capture", cmdPool(0, poolMetaCapture, maxPoolBuffers, b.c.HW.MetaSize), true},
	}
	for _, s := range steps {
		if _, err := b.command(ctx, s.name, s.in, s.back); err != nil {
			return err
		}
	}
	return nil
}

func (b *booter) allocCapture() error {
	if len(b.meta) == 0 {
		for i := 0; i < maxPoolBuffers; i++ {
			buf, err := b.alloc.Alloc(b.c.HW.MetaSize, dart.PageSize)
			if err != nil {
				return fmt.Errorf("meta surface: %w", err)
			}
			b.meta = append(b.meta, metaSlot{buf: buf})
		}
	}
	if len(b.frames) == 0 {
		w, h := int(b.preset.OutW), int(b.preset.OutH)
		stride := (w + 63) &^ 63
		ySize := stride * h
		uv := stride * h / 2
		for i := 0; i < captureSlots; i++ {
			buf, err := b.alloc.Alloc(ySize+uv, dart.PageSize)
			if err != nil {
				return fmt.Errorf("frame buffer: %w", err)
			}
			b.frames = append(b.frames, frameSlot{buf: buf, w: w, h: h, stride: stride, ySize: ySize})
		}
	}
	return nil
}

func (b *booter) submit(ctx context.Context) error {
	bh := b.byName["BUF_H2T"]
	if bh == nil {
		return fmt.Errorf("isp: firmware offered no BUF_H2T channel")
	}
	var metas []uint64
	var frames []submitFrame
	for i := range b.meta {
		if !b.meta[i].submitted {
			metas = append(metas, b.meta[i].buf.Bus)
		}
	}
	for i := range b.frames {
		if !b.frames[i].submitted {
			frames = append(frames, submitFrame{IOVA: b.frames[i].buf.Bus, YSize: b.frames[i].ySize})
		}
	}
	if len(metas)+len(frames) == 0 {
		return nil
	}
	buf, err := b.cmdBuf()
	if err != nil {
		return err
	}
	n, err := encodeSubmit(buf.Bytes, metas, frames)
	if err != nil {
		return err
	}
	msg := Msg{}
	msg.Arg[0] = buf.Bus
	msg.Arg[1] = uint64(n)
	if msg.Arg[1] < bufStatSize {
		msg.Arg[1] = bufStatSize
	}
	msg.Arg[2] = flagCommand
	if err := b.ringSend(ctx, bh, msg, cmdTimeout); err != nil {
		return fmt.Errorf("isp: submit buffers: %w", err)
	}
	for i := range b.meta {
		if !b.meta[i].submitted {
			b.meta[i].submitted = true
		}
	}
	for i := range b.frames {
		if !b.frames[i].submitted {
			b.frames[i].submitted = true
		}
	}
	return nil
}

func (b *booter) command(ctx context.Context, name string, payload []byte, readBack bool) ([]byte, error) {
	ioch := b.byName["IO"]
	if ioch == nil {
		return nil, fmt.Errorf("isp: %s: no IO channel", name)
	}
	buf, err := b.cmdBuf()
	if err != nil {
		return nil, err
	}
	if len(payload) > len(buf.Bytes) {
		return nil, fmt.Errorf("isp: %s is %d bytes", name, len(payload))
	}
	clear(buf.Bytes[:max(len(payload), bufStatSize)])
	copy(buf.Bytes, payload)
	outN := 0
	if readBack {
		outN = len(payload)
	}
	msg := Msg{}
	msg.Arg[0] = buf.Bus
	msg.Arg[1] = uint64(len(payload))
	msg.Arg[2] = uint64(outN)
	if err := b.ringSend(ctx, ioch, msg, cmdTimeout); err != nil {
		return nil, fmt.Errorf("isp: %s: %w", name, err)
	}
	if !readBack {
		return nil, nil
	}
	out := make([]byte, len(payload))
	copy(out, buf.Bytes[:len(payload)])
	return out, nil
}

// cmdArea is where commands and buffer lists go: inside the IPC surface,
// behind the boot arguments, as Asahi places them (isp_firmware_boot_stage2).
// The boot arguments give the firmware that surface to map for its own CPU;
// a command in a buffer of our own was never answered (2026-12-16 boot).
type cmdArea struct {
	Bytes []byte
	Bus   uint64
}

// cmdAreaSize holds a list of 32 buffers (16 metadata, 16 frames).
const cmdAreaSize = 16 + 2*maxPoolBuffers*0x40

func commandArea(ipc []byte, bus uint64, args int) (cmdArea, error) {
	off := args + bootArgsSize + 0x40
	if args < 0 || off+cmdAreaSize > len(ipc) {
		return cmdArea{}, fmt.Errorf("no room for commands behind the boot arguments at %#x", args)
	}
	return cmdArea{Bytes: ipc[off : off+cmdAreaSize : off+cmdAreaSize], Bus: bus + uint64(off)}, nil
}

func (b *booter) cmdBuf() (cmdArea, error) {
	if b.cmd.Bytes == nil {
		return cmdArea{}, fmt.Errorf("isp: no command area")
	}
	return b.cmd, nil
}

// stuck describes a request nobody answered: its slot, the doorbell and
// mailbox, the reports waiting in each ring, and the core's state.
func (b *booter) stuck(ch *ipcChan) string {
	m, _ := readMsg(ch.mem, ch.cursor)
	out := fmt.Sprintf("%s slot %d of %d (source %d) reads %#x %#x %#x; mailbox status %#x", ch.Name, ch.cursor, ch.Num, ch.Src,
		m.Arg[0], m.Arg[1], m.Arg[2], b.mbox.Read32(mboxIRQStatus))
	for _, name := range []string{"SHAREDMALLOC", "TERMINAL", "BUF_T2H", "IO_T2H", "DEBUG"} {
		if c := b.byName[name]; c != nil {
			m, _ := readMsg(c.mem, c.cursor)
			out += fmt.Sprintf("; %s (type %d) slot %d: %#x %#x %#x", name, c.Type, c.cursor, m.Arg[0], m.Arg[1], m.Arg[2])
		}
	}
	return fmt.Sprintf("%s; %d surfaces given; %s", out, len(b.surfs), b.state())
}

func (b *booter) ringSend(ctx context.Context, ch *ipcChan, msg Msg, timeout time.Duration) error {
	if err := writeMsg(ch.mem, ch.cursor, msg); err != nil {
		return err
	}
	b.doorbell(ch)
	deadline := time.Now().Add(timeout)
	for {
		b.serviceReports()
		if txDone(ch.mem, ch.cursor, msg) {
			ch.advance()
			return nil
		}
		if time.Now().After(deadline) {
			b.log("no answer: %s", b.stuck(ch))
			return fmt.Errorf("timed out on [%#x %#x %#x]", msg.Arg[0], msg.Arg[1], msg.Arg[2])
		}
		if err := sleep(ctx, time.Millisecond); err != nil {
			return err
		}
	}
}

func (b *booter) doorbell(ch *ipcChan) {
	if b.mbox2 == nil {
		return
	}
	b.mbox2.Write32(mbox2Doorbell, 1<<ch.Src)
}

func (b *booter) serviceReports() {
	b.ackIRQ()
	for _, name := range []string{"SHAREDMALLOC", "TERMINAL", "BUF_T2H"} {
		ch := b.byName[name]
		if ch == nil {
			continue
		}
		// Drain the ring, at most once around (ipc_chan_handle).
		for i := uint32(0); i < ch.Num && b.serviceOne(ch); i++ {
		}
	}
}

func (b *booter) ackIRQ() {
	if b.mbox2 == nil {
		return
	}
	st := b.mbox.Read32(mboxIRQStatus)
	if st != 0 {
		b.mbox2.Write32(mbox2Ack, st)
	}
}

// serviceOne answers the report at ch's cursor; false if there was none.
func (b *booter) serviceOne(ch *ipcChan) bool {
	// SHAREDMALLOC is a reply ring, not a report ring (2026-12-16 boot: its
	// first request, for the log, sat there unanswered and held up every
	// command). Only the rings godeep writes are off limits.
	if ch == nil || ch.Type == chanCommand {
		return false
	}
	m, err := readMsg(ch.mem, ch.cursor)
	if err != nil || m.idle() || m.acked() {
		return false
	}
	var rsp Msg
	ok := false
	switch ch.Name {
	case "SHAREDMALLOC":
		rsp, ok = b.onSM(m)
	case "TERMINAL":
		b.logTerminal(m)
		rsp.Arg[0] = flagAck
		ok = true
	case "BUF_T2H":
		rsp, ok = b.onBT(m)
	default:
		return false
	}
	if !ok {
		return false
	}
	if err := writeMsg(ch.mem, ch.cursor, rsp); err != nil {
		b.log("%s: %v", ch.Name, err)
		return false
	}
	b.doorbell(ch)
	ch.advance()
	return true
}

func (b *booter) onSM(m Msg) (Msg, bool) {
	var rsp Msg
	if m.Arg[0] != 0 {
		rsp.Arg[0] = m.Arg[0] | flagAck
		return rsp, true
	}
	size := int(m.Arg[1])
	if size <= 0 || size > 16<<20 {
		b.log("SHAREDMALLOC: refuse %#x bytes", m.Arg[1])
		return Msg{}, false
	}
	buf, err := b.alloc.Alloc(size, dart.PageSize)
	if err != nil {
		b.log("SHAREDMALLOC: %v", err)
		return Msg{}, false
	}
	clear(buf.Bytes)
	b.log("gave the firmware %#x bytes at bus %#x (type %#x)", size, buf.Bus, m.Arg[2])
	b.surfs = append(b.surfs, smSurf{buf: buf, typ: m.Arg[2]})
	if m.Arg[2] == surfMisc && size == btSurfSize {
		b.bt = buf
	}
	rsp.Arg[0] = buf.Bus | flagAck
	return rsp, true
}

func (b *booter) onBT(m Msg) (Msg, bool) {
	n := int(m.Arg[1])
	if n < 16 || n > 1<<20 {
		b.log("BUF_T2H: length %#x", m.Arg[1])
		return Msg{}, false
	}
	raw, err := b.lookup(m.Arg[0], n)
	if err != nil {
		if b.btMiss != m.Arg[0] {
			b.btMiss = m.Arg[0]
			b.log("BUF_T2H: %v", err)
		}
		return Msg{}, false
	}
	items, err := parseBufList(raw[:n])
	if err != nil {
		b.log("BUF_T2H: %v", err)
		return Msg{}, false
	}
	rendered := m.Arg[2] == flagRender
	for _, it := range items {
		if it.Pool == poolMeta {
			for i := range b.meta { // free for the next submit
				if uint32(it.IOVAs[0]) == uint32(b.meta[i].buf.Bus) {
					b.meta[i].submitted = false
				}
			}
			continue
		}
		b.noteReturn(it.IOVAs[0], rendered)
	}
	var rsp Msg
	rsp.Arg[0] = m.Arg[0] | flagAck
	rsp.Arg[2] = flagBufAck
	return rsp, true
}

func (b *booter) noteReturn(iova uint64, rendered bool) {
	for i := range b.frames {
		f := &b.frames[i]
		if iova != f.buf.Bus && uint32(iova) != uint32(f.buf.Bus) {
			continue
		}
		f.submitted = false
		if !rendered || !b.want {
			return
		}
		need := f.ySize + f.stride*f.h/2
		if need > len(f.buf.Bytes) {
			return
		}
		pix := make([]byte, need)
		copy(pix, f.buf.Bytes[:need])
		b.ready = append(b.ready, Frame{Width: f.w, Height: f.h, StrideY: f.stride, StrideUV: f.stride, NV12: pix, At: time.Now().Add(-latency)})
		return
	}
}

func (b *booter) logTerminal(m Msg) {
	n := int(m.Arg[1])
	if n <= 0 || n > 512 {
		return
	}
	raw, err := b.lookup(m.Arg[0]&^uint64(flagTerminalAck), n)
	if err != nil {
		return
	}
	text := strings.TrimRight(string(raw[:n]), "\x00\r\n")
	if text != "" && !b.quiet {
		b.log("fw: %s", text)
	}
}

func (b *booter) lookup(iova uint64, n int) ([]byte, error) {
	if n <= 0 {
		return nil, fmt.Errorf("bus %#x length %d", iova, n)
	}
	if p, err := b.translate(iova, n); err == nil {
		return p, nil
	}
	bufs := []*dma.Buffer{b.data, b.extra, b.bt}
	for _, s := range b.surfs {
		bufs = append(bufs, s.buf)
	}
	for _, f := range b.frames {
		bufs = append(bufs, f.buf)
	}
	for _, m := range b.meta {
		bufs = append(bufs, m.buf)
	}
	for _, buf := range bufs {
		if buf == nil {
			continue
		}
		end := buf.Bus + uint64(len(buf.Bytes))
		if iova >= buf.Bus && iova+uint64(n) <= end {
			off := int(iova - buf.Bus)
			return buf.Bytes[off : off+n], nil
		}
	}
	return nil, fmt.Errorf("bus %#x+%#x is not in an ISP surface", iova, n)
}

func (c *Camera) setStatus(s string) {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.status = s
	c.mu.Unlock()
}
