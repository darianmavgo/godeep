//go:build godeep

package gooutside

import (
	"context"
	"errors"
	"io"
)

func isHostOSPath(string) bool { return false }

func openHostSendSource(string) (sendSource, error) {
	return sendSource{}, errors.New("gooutside: host path unsupported on bare metal")
}

func saveIncomingHostFile(context.Context, string, string, int64, io.Reader, func(int64)) (string, error) {
	return "", errors.New("gooutside: host path unsupported on bare metal")
}

// ResolveInboxHostPath returns "" on bare-metal godeep (no host OS filesystem).
func ResolveInboxHostPath(string) string { return "" }
