//go:build !windows

package main

import "errors"

// RunOpenGLViewer is available on Windows desktop via opengl32.dll; use -export-html or -serve for WebGL on other OSes.
func RunOpenGLViewer(_ *ModelData) error {
	return errors.New("native opengl32 window is only supported on Windows; use -export-html or -serve for WebGL (OpenGL ES)")
}
