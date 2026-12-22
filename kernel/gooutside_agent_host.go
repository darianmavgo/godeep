//go:build !godeep

package kernel

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"

	"godeep/pkg/gooutside"
)

func hostAgentAvailable() bool {
	for _, bin := range []string{"agy", "claude", "grok"} {
		if _, err := exec.LookPath(bin); err == nil {
			return true
		}
	}
	return false
}

// buildHostAgentCommand maps an allowlisted AgentRequest to an official CLI
// binary name and non-interactive print-mode arguments. Never invokes a shell.
func buildHostAgentCommand(req gooutside.AgentRequest) (bin string, args []string, err error) {
	prompt := strings.TrimSpace(req.Prompt)
	if prompt == "" {
		return "", nil, errors.New("agent bridge: empty prompt")
	}
	switch strings.ToLower(strings.TrimSpace(req.Agent)) {
	case "", "agy", "antigravity", "gemini":
		bin = "agy"
		args = []string{"-p", "--output-format", "text"}
		if m := strings.TrimSpace(req.Model); m != "" {
			args = append(args, "--model", m)
		}
		if mode := strings.TrimSpace(req.Mode); mode != "" {
			switch mode {
			case "auto", "accept-edits", "plan":
				args = append(args, "--mode", mode)
			default:
				return "", nil, fmt.Errorf("agent bridge: unsupported agy mode %q", mode)
			}
		}
		if conv := strings.TrimSpace(req.Conversation); conv != "" {
			args = append(args, "--resume", conv)
		} else if req.Continue {
			args = append(args, "--continue")
		}
		args = append(args, prompt)
	case "claude":
		bin = "claude"
		args = []string{"-p"}
		if m := strings.TrimSpace(req.Model); m != "" {
			args = append(args, "--model", m)
		}
		if strings.TrimSpace(req.Mode) == "auto" {
			args = append(args, "--permission-mode", "auto")
		}
		if conv := strings.TrimSpace(req.Conversation); conv != "" {
			args = append(args, "--resume", conv)
		} else if req.Continue {
			args = append(args, "--continue")
		}
		args = append(args, prompt)
	case "grok":
		bin = "grok"
		args = []string{"-p"}
		if m := strings.TrimSpace(req.Model); m != "" {
			args = append(args, "--model", m)
		}
		args = append(args, prompt)
	default:
		return "", nil, fmt.Errorf("agent bridge: unsupported agent %q (want agy, claude, or grok)", req.Agent)
	}
	return bin, args, nil
}

// runHostAgent invokes the authenticated host CLI (e.g. `agy -p`) and streams
// its stdout chunks back to the calling godeep peer as gooutside.AgentEvents.
func runHostAgent(ctx context.Context, req gooutside.AgentRequest, send func(gooutside.AgentEvent) error) error {
	bin, args, err := buildHostAgentCommand(req)
	if err != nil {
		return err
	}
	path, err := exec.LookPath(bin)
	if err != nil {
		return fmt.Errorf("agent bridge: %q not installed on host peer (%w)", bin, err)
	}
	cmd := exec.CommandContext(ctx, path, args...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("agent bridge: start %s: %w", bin, err)
	}
	buf := make([]byte, 4096)
	for {
		n, rerr := stdout.Read(buf)
		if n > 0 {
			if serr := send(gooutside.AgentEvent{Kind: "text", Text: string(buf[:n])}); serr != nil {
				_ = cmd.Process.Kill()
				_ = cmd.Wait()
				return serr
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
			return rerr
		}
	}
	if err := cmd.Wait(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if len(msg) > 500 {
			msg = msg[:500]
		}
		if msg != "" {
			return fmt.Errorf("%s failed: %s (%w)", bin, msg, err)
		}
		return fmt.Errorf("%s failed: %w", bin, err)
	}
	return nil
}
