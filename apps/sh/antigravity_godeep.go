//go:build godeep

package sh

import (
	"context"
	"errors"
	"io"
)

func readAntigravityHostOAuth() ([]byte, error) {
	return nil, errors.New("agy auth import VOLUME:PATH")
}

func writeAntigravityHostOAuth(map[string]any) error { return nil }

func readAntigravityHostADC() ([]byte, string, error) {
	return nil, "", errors.New("agy auth import VOLUME:PATH")
}

func readAntigravityHostKey() (string, string, error) {
	return "", "", errors.New("agy auth key KEY")
}

func antigravityCanLoopbackLogin() bool { return false }

func antigravityLoopbackLogin(context.Context, io.Writer, string, string, string, string) (string, string, error) {
	return "", "", errors.New("loopback OAuth login is only available on hosted godeep")
}
