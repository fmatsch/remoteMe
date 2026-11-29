//go:build linux

package main

import (
	"image"
	"log"
	"sync"

	"github.com/kbinani/screenshot"
)

// Bildschirmzugriff unter Linux: Wayland (wlroots) oder X11.

var logged sync.Map

// logOnce protokolliert eine Meldung nur beim ersten Mal.
func logOnce(what string, err error) {
	if _, seen := logged.LoadOrStore(what, true); !seen {
		log.Println(what, err)
	}
}

func screenCount() int {
	if waylandSession() {
		return len(wlCap.displays())
	}
	return screenshot.NumActiveDisplays()
}

func screenBounds(i int) image.Rectangle {
	if waylandSession() {
		if d := wlCap.displays(); i >= 0 && i < len(d) {
			return d[i]
		}
		return image.Rectangle{}
	}
	return screenshot.GetDisplayBounds(i)
}

func screenCapture(r image.Rectangle) (*image.RGBA, error) {
	if waylandSession() {
		return wlCap.capture(r)
	}
	return screenshot.CaptureRect(r)
}
