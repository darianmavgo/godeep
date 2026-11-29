package sh

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io/fs"
	"strings"

	"godeep/kernel/adt"
	"godeep/kernel/fdt"
	"godeep/kernel/proc"
)

func init() {
	builtins["adt"] = builtin{
		usage: "adt [-v] [-f VOLUME:PATH] [NODE_PATH]: list the Apple/boot device tree (or a binary ADT/DTB file); -v shows all properties",
		run:   devtreeCmd,
	}
	builtins["devtree"] = builtin{
		usage: "devtree [-v] [-f VOLUME:PATH] [NODE_PATH]: list the boot device tree (or a binary ADT/DTB file); -v shows all properties",
		run:   devtreeCmd,
	}
}

func devtreeCmd(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	var verbose bool
	var filePath, nodePath string

	for i := 0; i < len(args); i++ {
		a := args[i]
		switch a {
		case "-v", "-p":
			verbose = true
		case "-f", "-adt":
			if i+1 >= len(args) {
				return errors.New("usage: adt [-v] [-f VOLUME:PATH] [NODE_PATH]")
			}
			i++
			filePath = args[i]
		default:
			if strings.HasPrefix(a, "-") {
				return fmt.Errorf("unknown flag %q (usage: adt [-v] [-f VOLUME:PATH] [NODE_PATH])", a)
			}
			if filePath == "" && strings.Contains(a, ":") && !strings.HasPrefix(a, "/") {
				filePath = a
			} else if nodePath == "" {
				nodePath = a
			} else {
				return errors.New("usage: adt [-v] [-f VOLUME:PATH] [NODE_PATH]")
			}
		}
	}

	if nodePath != "" && !strings.HasPrefix(nodePath, "/") {
		nodePath = "/" + nodePath
	}

	if filePath != "" {
		fsys, rel, err := openPath(ctx, env, filePath)
		if err != nil {
			return err
		}
		blob, err := fs.ReadFile(fsys, rel)
		if err != nil {
			return err
		}
		// Auto-detect FDT (magic 0xd00dfeed) vs. native binary Apple Device Tree (ADT).
		if len(blob) >= 4 && binary.BigEndian.Uint32(blob[:4]) == 0xd00dfeed {
			root, err := fdt.Parse(blob)
			if err != nil {
				return err
			}
			return printFDT(env, root, nodePath, verbose)
		}
		root, err := adt.Parse(blob)
		if err != nil {
			return err
		}
		return printADT(env, root, nodePath, verbose)
	}

	if env.DeviceTree == nil {
		return errors.New("no device tree on this board (pass -f VOLUME:PATH to inspect a binary ADT or DTB file)")
	}
	return printFDT(env, env.DeviceTree, nodePath, verbose)
}

func printFDT(env Env, root *fdt.Node, nodePath string, verbose bool) error {
	target := root
	if nodePath != "" && nodePath != "/" {
		target = root.Find(strings.TrimSuffix(nodePath, "/"))
		if target == nil {
			return fmt.Errorf("device tree node %q not found", nodePath)
		}
	}
	target.Format(env.out(), verbose)
	return nil
}

func printADT(env Env, root *adt.Node, nodePath string, verbose bool) error {
	target := root
	if nodePath != "" && nodePath != "/" {
		target = root.Find(strings.TrimSuffix(nodePath, "/"))
		if target == nil {
			return fmt.Errorf("apple device tree node %q not found", nodePath)
		}
	}
	target.Format(env.out(), verbose)
	return nil
}
