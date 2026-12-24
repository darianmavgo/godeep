package osvault

import (
	"errors"
	"unsafe"

	"golang.org/x/sys/windows"
)

// DPAPI with the key of the person who is signed in to Windows, as Chromium's
// os_crypt_win.cc uses it.
const kind = "dpapi"

func wrap(key []byte) ([]byte, error) {
	if len(key) == 0 {
		return nil, errors.New("osvault: no key")
	}
	var out windows.DataBlob
	if err := windows.CryptProtectData(blob(key), nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out); err != nil {
		return nil, err
	}
	return taken(out), nil
}

func unwrap(wrapped []byte) ([]byte, error) {
	if len(wrapped) == 0 {
		return nil, ErrOther
	}
	var out windows.DataBlob
	if err := windows.CryptUnprotectData(blob(wrapped), nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out); err != nil {
		return nil, errors.Join(ErrOther, err)
	}
	return taken(out), nil
}

func blob(b []byte) *windows.DataBlob {
	return &windows.DataBlob{Size: uint32(len(b)), Data: &b[0]}
}

// taken copies what Windows has made and gives its memory back.
func taken(b windows.DataBlob) []byte {
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(b.Data)))
	in := unsafe.Slice(b.Data, b.Size)
	out := append([]byte(nil), in...)
	clear(in)
	return out
}
