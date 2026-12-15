// Command linuxref turns what Omarchy (Asahi Linux) recorded on this Mac
// (tools/omarchy, written to GODEEPDATA) into things godeep's drivers are
// built and checked against (docs/mac/UseOmarchy.md):
//
//	linuxref all                  import, rtkit and coverage for new captures (make omarchy-ref)
//	linuxref import [-from DIR]   copy new captures, sanitized, to testdata/linuxref/
//	linuxref rtkit DIR...         split a capture's RTKit trace per coprocessor (DIR/rtkit/NAME.trace)
//	linuxref coverage [DIR]       what Linux drives on this Mac vs godeep's drivers (docs/mac/LinuxCoverage.md)
//	linuxref rtkitdiff [-dev NAME] [-mgmt] LINUX GODEEP
//	                              the first place godeep's mailbox exchange differs from Linux's
//
// Run from the repository root, on macOS (GODEEPDATA mounts at
// /Volumes/GODEEPDATA).
package linuxref

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
)

const (
	defaultFrom = "/Volumes/GODEEPDATA/omarchy"
	refDir      = "testdata/linuxref"
	coverageDoc = "docs/mac/LinuxCoverage.md"
)

func Main() {
	if len(os.Args) < 2 {
		usage()
	}
	cmd, args := os.Args[1], os.Args[2:]
	var err error
	switch cmd {
	case "all":
		err = runAll(args)
	case "import":
		_, err = runImport(args)
	case "rtkit":
		err = runRTKit(args)
	case "coverage":
		err = runCoverage(args)
	case "rtkitdiff":
		err = runDiff(args)
	default:
		usage()
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "linuxref:", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: linuxref all | import [-from DIR] | rtkit DIR... | coverage [DIR] | rtkitdiff [-dev NAME] [-mgmt] LINUX GODEEP")
	os.Exit(2)
}

func runAll(args []string) error {
	dirs, err := runImport(args)
	if err != nil {
		return err
	}
	if err := runRTKit(dirs); err != nil {
		return err
	}
	return runCoverage(nil)
}

func runImport(args []string) ([]string, error) {
	fs := flag.NewFlagSet("import", flag.ExitOnError)
	from := fs.String("from", defaultFrom, "where tools/omarchy wrote its captures")
	to := fs.String("to", refDir, "where imported captures go")
	fs.Parse(args)
	dirs, err := importAll(*from, *to)
	if err != nil {
		return nil, err
	}
	if len(dirs) == 0 {
		fmt.Printf("nothing new in %s\n", *from)
	}
	for _, d := range dirs {
		fmt.Printf("imported %s\n", d)
	}
	return dirs, nil
}

func runRTKit(dirs []string) error {
	for _, d := range dirs {
		devs, err := splitCapture(d)
		if err != nil {
			return fmt.Errorf("%s: %w", d, err)
		}
		names := make([]string, 0, len(devs))
		for n := range devs {
			names = append(names, n)
		}
		sort.Strings(names)
		for _, n := range names {
			fmt.Printf("%s: %s: %d messages\n", d, filepath.Join("rtkit", n+".trace"), devs[n])
		}
	}
	return nil
}

func runCoverage(args []string) error {
	dir := ""
	if len(args) > 0 {
		dir = args[0]
	} else {
		dir = newestCapture(refDir)
	}
	if dir == "" {
		return fmt.Errorf("no capture with bindings.tsv in %s yet (make omarchy-ref after capture.sh)", refDir)
	}
	md, err := coverage(dir, ".")
	if err != nil {
		return err
	}
	if err := os.WriteFile(coverageDoc, []byte(md), 0o644); err != nil {
		return err
	}
	fmt.Printf("wrote %s (from %s)\n", coverageDoc, dir)
	return nil
}

func runDiff(args []string) error {
	fs := flag.NewFlagSet("rtkitdiff", flag.ExitOnError)
	dev := fs.String("dev", "", "in GODEEP, only lines from this device (as godeep names it: smc, nvme0, dcp0, ...)")
	mgmt := fs.Bool("mgmt", false, "compare only the management endpoint (the RTKit handshake)")
	fs.Parse(args)
	if fs.NArg() != 2 {
		return fmt.Errorf("usage: rtkitdiff [-dev NAME] [-mgmt] LINUX GODEEP")
	}
	out, same, err := diffFiles(fs.Arg(0), fs.Arg(1), *dev, *mgmt)
	if err != nil {
		return err
	}
	fmt.Print(out)
	if !same {
		os.Exit(3)
	}
	return nil
}
