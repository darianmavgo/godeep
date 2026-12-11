package goboot

import (
	"bufio"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"time"

	"godeep/pkg/goboot/proxy"
)

// runProxy is the host side of the proxy (a small subset of Asahi's
// proxyclient, wire compatible with GoBoot and m1n1):
//
//	godeep goboot proxy -dev /dev/cu.usbmodemXXXX nop
//	godeep goboot proxy -dev ... chipid | bootargs | base
//	godeep goboot proxy -dev ... read32 ADDR | write32 ADDR VALUE
//	godeep goboot proxy -dev ... dump ADDR LEN FILE | load ADDR FILE
func runProxy(args []string) error {
	fs := flag.NewFlagSet("proxy", flag.ExitOnError)
	devPath := fs.String("dev", os.Getenv("M1N1DEVICE"), "serial device of the proxy (USB CDC-ACM); M1N1DEVICE as for proxyclient")
	tcp := fs.String("tcp", "", "host:port of a proxy on a socket instead")
	fast := fs.Bool("fast", true, "ask to turn data checksums off (USB only; refused on a UART)")
	fs.Parse(args)
	if fs.NArg() < 1 {
		usage()
	}
	var rw io.ReadWriteCloser
	var err error
	switch {
	case *tcp != "":
		rw, err = net.DialTimeout("tcp", *tcp, 5*time.Second)
	case *devPath != "":
		rw, err = openSerial(*devPath)
	default:
		return fmt.Errorf("give -dev or -tcp")
	}
	if err != nil {
		return err
	}
	defer rw.Close()
	c := &proxy.Client{RW: struct {
		io.Reader
		io.Writer
	}{bufio.NewReader(rw), rw}}
	var feat uint64
	if *fast {
		feat = proxy.FeatDisableDataCsums
	}
	if _, err := c.Nop(feat); err != nil {
		return err
	}
	num := func(i int) (uint64, error) {
		if fs.NArg() <= i {
			return 0, fmt.Errorf("%s: missing argument", fs.Arg(0))
		}
		return strconv.ParseUint(fs.Arg(i), 0, 64)
	}
	switch fs.Arg(0) {
	case "nop":
		fmt.Println("proxy is up")
	case "chipid", "bootargs", "base":
		op := map[string]uint64{"chipid": proxy.PGetChipID, "bootargs": proxy.PGetBootArgs, "base": proxy.PGetBase}[fs.Arg(0)]
		v, err := c.Call(op)
		if err != nil {
			return err
		}
		fmt.Printf("%#x\n", v)
	case "read32":
		a, err := num(1)
		if err != nil {
			return err
		}
		v, err := c.Call(proxy.PRead32, a)
		if err != nil {
			return err
		}
		fmt.Printf("%#x: %#08x\n", a, v)
	case "write32":
		a, err := num(1)
		if err != nil {
			return err
		}
		v, err := num(2)
		if err != nil {
			return err
		}
		_, err = c.Call(proxy.PWrite32, a, v)
		return err
	case "dump":
		a, err := num(1)
		if err != nil {
			return err
		}
		n, err := num(2)
		if err != nil {
			return err
		}
		if fs.NArg() < 4 {
			return fmt.Errorf("dump ADDR LEN FILE")
		}
		b, err := c.Read(a, int(n))
		if err != nil {
			return err
		}
		return os.WriteFile(fs.Arg(3), b, 0o644)
	case "load":
		a, err := num(1)
		if err != nil {
			return err
		}
		if fs.NArg() < 3 {
			return fmt.Errorf("load ADDR FILE")
		}
		b, err := os.ReadFile(fs.Arg(2))
		if err != nil {
			return err
		}
		return c.Write(a, b)
	default:
		usage()
	}
	return nil
}
