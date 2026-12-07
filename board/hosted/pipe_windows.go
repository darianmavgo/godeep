//go:build windows && !godeep

package hosted

import (
	"context"
	"fmt"
	"net"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"
)

// currentUserSID returns the current Windows user's SID string (e.g. "S-1-5-21-...").
func currentUserSID() (string, error) {
	tok, err := windows.OpenCurrentProcessToken()
	if err != nil {
		return "", err
	}
	defer tok.Close()
	tu, err := tok.GetTokenUser()
	if err != nil {
		return "", err
	}
	return tu.User.Sid.String(), nil
}

// ControlPipePath returns the deterministic per-user Windows Named Pipe path
// shared by godeep.exe and GoDeepUI.exe: `\\.\pipe\godeep-<UserSID>`.
func ControlPipePath() (string, string, error) {
	sid, err := currentUserSID()
	if err != nil {
		return "", "", fmt.Errorf("resolve user SID: %w", err)
	}
	return `\\.\pipe\godeep-` + sid, sid, nil
}

// ListenControlPipe opens the Windows Named Pipe listener restricted by DACL
// exclusively to the logged-in user's SID.
func ListenControlPipe() (net.Listener, error) {
	pipePath, sid, err := ControlPipePath()
	if err != nil {
		return nil, err
	}
	return listenPipeAt(pipePath, sid)
}

func listenPipeAt(pipePath, sid string) (net.Listener, error) {
	cfg := &winio.PipeConfig{
		// Protected DACL granting Generic All (GA) solely to the current user's SID.
		SecurityDescriptor: "D:P(A;;GA;;;" + sid + ")",
		InputBufferSize:    64 << 10,
		OutputBufferSize:   64 << 10,
	}
	return winio.ListenPipe(pipePath, cfg)
}

// DialControlPipe connects to the running user's godeep.exe Named Pipe.
func DialControlPipe(ctx context.Context) (net.Conn, error) {
	pipePath, _, err := ControlPipePath()
	if err != nil {
		return nil, err
	}
	return winio.DialPipeContext(ctx, pipePath)
}
