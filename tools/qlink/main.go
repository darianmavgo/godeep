// Command qlink is the dev-machine QUIC peer client for godeep's qlinkd (:5640).
//
// Usage:
//
//	go run ./tools/qlink 10.211.55.4:5640 exec "ps"
//	go run ./tools/qlink 10.211.55.4:5640 logs
//	go run ./tools/qlink 10.211.55.4:5640 shot bin/qlink-shot.jpg
package main

import (
	"context"
	"fmt"
	"net"
	"os"
	"strings"
	"time"

	"godeep/pkg/qlink"
)

func main() {
	if len(os.Args) < 3 {
		fmt.Fprintf(os.Stderr, "usage: qlink HOST:PORT <exec CMD... | logs | shot OUT.jpg>\n")
		os.Exit(2)
	}
	addr := os.Args[1]
	sub := os.Args[2]

	pc, err := net.ListenPacket("udp", ":0")
	if err != nil {
		fmt.Fprintf(os.Stderr, "qlink: listen udp: %v\n", err)
		os.Exit(1)
	}
	defer pc.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	cl, err := qlink.Dial(ctx, pc, addr)
	if err != nil {
		fmt.Fprintf(os.Stderr, "qlink: dial %s: %v\n", addr, err)
		os.Exit(1)
	}
	defer cl.Close()

	switch sub {
	case "exec":
		if len(os.Args) < 4 {
			fmt.Fprintln(os.Stderr, "usage: qlink HOST:PORT exec CMD...")
			os.Exit(2)
		}
		out, err := cl.Exec(ctx, strings.Join(os.Args[3:], " "))
		if err != nil {
			fmt.Fprintf(os.Stderr, "qlink: exec: %v\n", err)
			os.Exit(1)
		}
		_, _ = os.Stdout.Write(out)
	case "logs":
		out, err := cl.Logs(ctx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "qlink: logs: %v\n", err)
			os.Exit(1)
		}
		_, _ = os.Stdout.Write(out)
	case "shot":
		outPath := "bin/qlink-shot.jpg"
		if len(os.Args) >= 4 {
			outPath = os.Args[3]
		}
		frame, err := cl.Frame(ctx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "qlink: frame: %v\n", err)
			os.Exit(1)
		}
		if len(frame) == 0 {
			fmt.Fprintln(os.Stderr, "qlink: empty frame")
			os.Exit(1)
		}
		if err := os.WriteFile(outPath, frame, 0644); err != nil {
			fmt.Fprintf(os.Stderr, "qlink: write %s: %v\n", outPath, err)
			os.Exit(1)
		}
		fmt.Printf("qlink: saved %s (%d bytes)\n", outPath, len(frame))
	default:
		fmt.Fprintf(os.Stderr, "unknown subcommand %q (want exec, logs, shot)\n", sub)
		os.Exit(2)
	}
}
