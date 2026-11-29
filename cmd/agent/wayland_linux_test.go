//go:build linux

package main

import (
	"strings"
	"testing"
)

func TestWaylandWire(t *testing.T) {
	m := wlMsg{}.u(7).s("wl_shm").i(-1)
	d := &wlData{b: m}
	if d.u32() != 7 || d.str() != "wl_shm" || d.i32() != -1 {
		t.Fatal("Kodierung/Dekodierung falsch")
	}
}

func TestWaylandKeymap(t *testing.T) {
	k := wlKeymap([]rune{'ß', '@'})
	for _, want := range []string{"<I130> = 138;", "key <I130> {[ U00DF ]};", "key <I131> {[ U0040 ]};", "key <I28> {[ Return ]};", "modifier_map Control"} {
		if !strings.Contains(k, want) {
			t.Errorf("fehlt: %s", want)
		}
	}
	if strings.Count(k, "<I28> = ") != 1 {
		t.Error("Tastencode doppelt definiert")
	}
}
