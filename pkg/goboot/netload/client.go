package netload

import (
	"fmt"
	"io"
	"net"
	"time"

	"godeep/pkg/goboot/netslot"
)

// Client is the destation side of netload.
type Client struct {
	RW io.ReadWriter
}

// Dial connects to a GoBoot netload server.
func Dial(addr string, timeout time.Duration) (*Client, net.Conn, error) {
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	c, err := net.DialTimeout("tcp", addr, timeout)
	if err != nil {
		return nil, nil, err
	}
	return &Client{RW: c}, c, nil
}

func (c *Client) roundTrip(cmd uint16, flags uint32, body []byte) (Reply, error) {
	if err := WriteFrame(c.RW, cmd, flags, body); err != nil {
		return Reply{}, err
	}
	h, repBody, err := ReadFrame(c.RW)
	if err != nil {
		return Reply{}, err
	}
	if h.Cmd != CmdReply {
		return Reply{}, fmt.Errorf("netload: expected reply, got cmd %d", h.Cmd)
	}
	rep, err := DecodeReply(repBody)
	if err != nil {
		return Reply{}, err
	}
	if rep.Status != StatusOK {
		return rep, fmt.Errorf("netload: status %d: %s", rep.Status, rep.Message)
	}
	return rep, nil
}

// Hello checks the link.
func (c *Client) Hello() (string, error) {
	rep, err := c.roundTrip(CmdHello, 0, nil)
	return rep.Message, err
}

// PushOptions controls Put.
type PushOptions struct {
	Slot   netslot.Slot
	Select bool // mark active after write
	Boot   bool // request reboot after
	Built  time.Time
	From   string
}

// PutResult is what Put wrote.
type PutResult struct {
	Raw, Gzipped int
	Message      string
	Took         time.Duration
}

// Put sends an arm64 Image (or Image.gz) into slot.
// If opt.Slot is empty, Put targets the inactive slot (Status active, then Other).
func (c *Client) Put(img []byte, opt PushOptions) (PutResult, error) {
	if opt.Slot == "" {
		text, err := c.Status()
		if err != nil {
			return PutResult{}, fmt.Errorf("netload: resolve inactive slot: %w", err)
		}
		opt.Slot = InactiveSlot(ActiveFromStatus(text))
	}
	start := time.Now()
	gz, raw, err := PrepareImage(img)
	if err != nil {
		return PutResult{}, err
	}
	var flags uint32
	if opt.Select {
		flags |= FlagSelectAfter
	}
	if opt.Boot {
		flags |= FlagBootAfter
	}
	body := EncodePutBody(PutBody{
		Slot:    opt.Slot,
		RawSize: uint64(raw),
		GzSize:  uint64(len(gz)),
		Built:   opt.Built,
		From:    opt.From,
		Image:   gz,
	})
	rep, err := c.roundTrip(CmdPut, flags, body)
	if err != nil {
		return PutResult{}, err
	}
	return PutResult{Raw: raw, Gzipped: len(gz), Message: rep.Message, Took: time.Since(start)}, nil
}

// Select marks slot active for the next boot.
func (c *Client) Select(slot netslot.Slot, boot bool) error {
	var flags uint32
	if boot {
		flags |= FlagBootAfter
	}
	_, err := c.roundTrip(CmdSelect, flags, EncodeSelectBody(slot))
	return err
}

// Status asks the server for slot state.
func (c *Client) Status() (string, error) {
	rep, err := c.roundTrip(CmdStatus, 0, nil)
	return rep.Message, err
}

// Boot asks GoBoot to reboot into the active slot.
func (c *Client) Boot() error {
	_, err := c.roundTrip(CmdBoot, 0, nil)
	return err
}
