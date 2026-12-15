// Command pdlook plays a visual scenario on godeep's desktop in Parallels
// and writes a report (tools/pdlook/look has the details and the scenario
// language). make parallels runs it after every boot; make check-parallels runs the
// same scenario as a Go test (tests/parallels TestParallelsLook).
//
//	pdlook -scenario tools/pdlook/scenarios/desktop.look [-approve]
//
// Exit status 1 if a step failed or anything was found.
package pdlook

import (
	"flag"
	"fmt"
	"os"

	"godeep/tools/pdlook/look"
)

func Main() {
	var o look.Options
	flag.StringVar(&o.VM, "vm", "GoDeep", "Parallels VM name")
	flag.StringVar(&o.Scenario, "scenario", "tools/pdlook/scenarios/desktop.look", "scenario file")
	flag.StringVar(&o.Out, "out", "bin/parallels/look", "output directory")
	flag.StringVar(&o.Golden, "golden", "tools/pdlook/golden", "golden PNG directory")
	flag.BoolVar(&o.Approve, "approve", false, "save this run's guest frames as the golden ones")
	flag.StringVar(&o.Key, "key", "bin/ssh/id_ed25519", "ssh private key")
	flag.StringVar(&o.Known, "known", "bin/ssh/known_hosts", "ssh known_hosts file")
	flag.StringVar(&o.Host, "host", "", "godeep's address (default: the VM's DHCP lease)")
	flag.StringVar(&o.Sock, "sock", "bin/parallels/serial.sock", "the VM's serial socket")
	flag.BoolVar(&o.NoHost, "nohost", false, "skip prlctl capture (guest frames only)")
	flag.Parse()
	res, err := look.Run(o)
	if err != nil {
		fmt.Fprintln(os.Stderr, "pdlook:", err)
		os.Exit(2)
	}
	fmt.Printf("pdlook: %d shots, %d findings; report: %s\n", res.Shots, res.Findings, res.Report)
	if res.StepErr != nil {
		fmt.Println("pdlook: step failed:", res.StepErr)
	}
	if res.StepErr != nil || res.Findings > 0 {
		os.Exit(1)
	}
}
