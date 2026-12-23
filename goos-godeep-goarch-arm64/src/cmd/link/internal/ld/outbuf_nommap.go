// Copyright 2019 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

//go:build !unix && !windows

package ld

// Mmap makes the output buffer filesize bytes, in memory: munmap writes it
// to the file. As with a mapping, what is written so far is kept, and the
// linker writes its parts in parallel.
func (out *OutBuf) Mmap(filesize uint64) error {
	oldlen := len(out.buf)
	if uint64(oldlen+len(out.heap)) > filesize {
		panic("mmap size too small")
	}
	buf := make([]byte, filesize)
	copy(buf, out.buf)
	copy(buf[oldlen:], out.heap)
	out.buf, out.heap = buf, out.heap[:0]
	return nil
}

func (out *OutBuf) munmap() {
	if out.buf == nil {
		return
	}
	if out.f != nil {
		if _, err := out.f.Write(out.buf); err != nil {
			Exitf("writing output file failed: %v", err)
		}
	}
	out.buf = nil
}
