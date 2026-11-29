//go:build !linux

package main

import (
	"image"

	"github.com/kbinani/screenshot"
)

func screenCount() int                                     { return screenshot.NumActiveDisplays() }
func screenBounds(i int) image.Rectangle                   { return screenshot.GetDisplayBounds(i) }
func screenCapture(r image.Rectangle) (*image.RGBA, error) { return screenshot.CaptureRect(r) }
