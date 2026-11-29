//go:build linux

package main

// Schlanker Wayland-Client für wlroots-Compositoren (labwc auf Raspberry Pi OS, sway ...):
// nur das, was die Fernwartung braucht – Bildschirmaufnahme (wlr-screencopy), virtueller Zeiger
// und virtuelle Tastatur. GNOME und KDE bieten diese Protokolle nicht an.

import (
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

func waylandSession() bool { return os.Getenv("WAYLAND_DISPLAY") != "" }

type wlGlobal struct {
	name, version uint32
}

type wlOutput struct {
	id                  uint32
	x, y, w, h          int
	global, bindVersion uint32
}

type wlConn struct {
	c       *net.UnixConn
	buf     []byte
	next    uint32
	free    []uint32
	handler map[uint32]func(op uint16, d *wlData)
	globals map[string]wlGlobal
	outputs []*wlOutput
	err     error

	registry uint32
}

// wlData liest die Argumente eines Ereignisses.
type wlData struct{ b []byte }

func (d *wlData) u32() uint32 {
	if len(d.b) < 4 {
		d.b = nil
		return 0
	}
	v := binary.LittleEndian.Uint32(d.b)
	d.b = d.b[4:]
	return v
}
func (d *wlData) i32() int { return int(int32(d.u32())) }
func (d *wlData) str() string {
	n := int(d.u32())
	p := (n + 3) &^ 3
	if n == 0 || p > len(d.b) {
		d.b = nil
		return ""
	}
	s := string(d.b[:n-1])
	d.b = d.b[p:]
	return s
}

// wlMsg baut die Argumente einer Anfrage.
type wlMsg []byte

func (m wlMsg) u(v uint32) wlMsg { return binary.LittleEndian.AppendUint32(m, v) }
func (m wlMsg) i(v int) wlMsg    { return m.u(uint32(int32(v))) }
func (m wlMsg) s(v string) wlMsg {
	m = m.u(uint32(len(v) + 1))
	m = append(m, v...)
	m = append(m, 0)
	for len(m)%4 != 0 {
		m = append(m, 0)
	}
	return m
}

func wlDial() (*wlConn, error) {
	name := os.Getenv("WAYLAND_DISPLAY")
	if name == "" {
		return nil, errors.New("keine Wayland-Sitzung")
	}
	if !filepath.IsAbs(name) {
		name = filepath.Join(os.Getenv("XDG_RUNTIME_DIR"), name)
	}
	c, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: name, Net: "unix"})
	if err != nil {
		return nil, err
	}
	w := &wlConn{c: c, next: 2, handler: map[uint32]func(uint16, *wlData){}, globals: map[string]wlGlobal{}}
	w.handler[1] = func(op uint16, d *wlData) {
		switch op {
		case 0: // error
			obj, code, text := d.u32(), d.u32(), d.str()
			w.err = fmt.Errorf("Wayland-Fehler (Objekt %d, Code %d): %s", obj, code, text)
		case 1: // delete_id
			id := d.u32()
			delete(w.handler, id)
			w.free = append(w.free, id)
		}
	}
	registry := w.newID()
	var outputs []wlGlobal
	w.handler[registry] = func(op uint16, d *wlData) {
		if op == 0 {
			n, iface, v := d.u32(), d.str(), d.u32()
			if iface == "wl_output" {
				outputs = append(outputs, wlGlobal{n, v})
			} else {
				w.globals[iface] = wlGlobal{n, v}
			}
		}
	}
	w.send(1, 1, wlMsg{}.u(registry), -1) // get_registry
	if err := w.roundtrip(); err != nil {
		c.Close()
		return nil, err
	}
	for _, g := range outputs {
		o := &wlOutput{global: g.name, bindVersion: min(g.version, 2)}
		o.id = w.bindGlobal(registry, "wl_output", g.name, o.bindVersion)
		w.handler[o.id] = func(op uint16, d *wlData) {
			switch op {
			case 0: // geometry
				o.x, o.y = d.i32(), d.i32()
			case 1: // mode
				if flags, mw, mh := d.u32(), d.i32(), d.i32(); flags&1 != 0 {
					o.w, o.h = mw, mh
				}
			}
		}
		w.outputs = append(w.outputs, o)
	}
	w.registry = registry
	return w, w.roundtrip()
}

// bind meldet sich bei einem globalen Dienst an.
func (w *wlConn) bind(iface string, maxVersion uint32) (uint32, uint32, error) {
	g, ok := w.globals[iface]
	if !ok {
		return 0, 0, fmt.Errorf("der Compositor bietet %s nicht an", iface)
	}
	v := min(g.version, maxVersion)
	return w.bindGlobal(w.registry, iface, g.name, v), v, nil
}

func (w *wlConn) bindGlobal(registry uint32, iface string, name, version uint32) uint32 {
	id := w.newID()
	w.send(registry, 0, wlMsg{}.u(name).s(iface).u(version).u(id), -1)
	return id
}

func (w *wlConn) newID() uint32 {
	if n := len(w.free); n > 0 {
		id := w.free[n-1]
		w.free = w.free[:n-1]
		return id
	}
	w.next++
	return w.next - 1
}

// send schickt eine Anfrage; fd >= 0 wird als Dateideskriptor mitgegeben.
func (w *wlConn) send(obj uint32, op uint16, args wlMsg, fd int) {
	if w.err != nil {
		return
	}
	msg := wlMsg{}.u(obj).u(uint32(8+len(args))<<16 | uint32(op))
	msg = append(msg, args...)
	var oob []byte
	if fd >= 0 {
		oob = syscall.UnixRights(fd)
	}
	w.c.SetWriteDeadline(time.Now().Add(3 * time.Second))
	if _, _, err := w.c.WriteMsgUnix(msg, oob, nil); err != nil {
		w.err = err
	}
}

// dispatch verarbeitet mindestens ein Ereignis.
func (w *wlConn) dispatch() error {
	for {
		if len(w.buf) >= 8 {
			obj := binary.LittleEndian.Uint32(w.buf)
			so := binary.LittleEndian.Uint32(w.buf[4:])
			size := int(so >> 16)
			if size < 8 {
				return errors.New("Wayland: ungültige Nachricht")
			}
			if len(w.buf) >= size {
				d := &wlData{b: w.buf[8:size]}
				if h := w.handler[obj]; h != nil {
					h(uint16(so), d)
				}
				w.buf = w.buf[size:]
				return w.err
			}
		}
		tmp := make([]byte, 4096)
		w.c.SetReadDeadline(time.Now().Add(3 * time.Second))
		n, err := w.c.Read(tmp)
		if err != nil {
			w.err = err
			return err
		}
		w.buf = append(w.buf, tmp[:n]...)
	}
}

func (w *wlConn) waitFor(done func() bool) error {
	for !done() {
		if w.err != nil {
			return w.err
		}
		if err := w.dispatch(); err != nil {
			return err
		}
	}
	return w.err
}

func (w *wlConn) roundtrip() error {
	cb := w.newID()
	done := false
	w.handler[cb] = func(uint16, *wlData) { done = true }
	w.send(1, 0, wlMsg{}.u(cb), -1) // sync
	return w.waitFor(func() bool { return done })
}

func (w *wlConn) close() { w.c.Close() }

func (o *wlOutput) bounds() image.Rectangle { return image.Rect(o.x, o.y, o.x+o.w, o.y+o.h) }

func memfd(size int) (int, []byte, error) {
	fd, err := unix.MemfdCreate("remoteme", unix.MFD_CLOEXEC)
	if err != nil {
		return -1, nil, err
	}
	if err := unix.Ftruncate(fd, int64(size)); err != nil {
		unix.Close(fd)
		return -1, nil, err
	}
	data, err := unix.Mmap(fd, 0, size, unix.PROT_READ|unix.PROT_WRITE, unix.MAP_SHARED)
	if err != nil {
		unix.Close(fd)
		return -1, nil, err
	}
	return fd, data, nil
}

// ---- Bildschirmaufnahme ----

type wlCapture struct {
	cursor                      int // 1: Mauszeiger mit aufnehmen (nur für Tests)
	mu                          sync.Mutex
	conn                        *wlConn
	manager, shm, version       uint32
	pool, buffer                uint32
	mem                         []byte
	fmt_, width, height, stride uint32
}

var wlCap wlCapture

func (c *wlCapture) connect() error {
	if c.conn != nil && c.conn.err == nil {
		return nil
	}
	c.reset()
	conn, err := wlDial()
	if err != nil {
		return err
	}
	shm, _, err := conn.bind("wl_shm", 1)
	if err != nil {
		conn.close()
		return err
	}
	mgr, v, err := conn.bind("zwlr_screencopy_manager_v1", 3)
	if err != nil {
		conn.close()
		return err
	}
	c.conn, c.shm, c.manager, c.version = conn, shm, mgr, v
	return conn.roundtrip()
}

func (c *wlCapture) reset() {
	if c.mem != nil {
		unix.Munmap(c.mem)
	}
	if c.conn != nil {
		c.conn.close()
	}
	c.conn, c.mem, c.pool, c.buffer = nil, nil, 0, 0
}

func (c *wlCapture) displays() []image.Rectangle {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.connect() != nil {
		return nil
	}
	if c.conn.roundtrip() != nil { // Änderungen (Auflösung, Monitor) abholen
		return nil
	}
	var out []image.Rectangle
	for _, o := range c.conn.outputs {
		if o.w > 0 && o.h > 0 {
			out = append(out, o.bounds())
		}
	}
	return out
}

func (c *wlCapture) capture(r image.Rectangle) (*image.RGBA, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.connect(); err != nil {
		return nil, err
	}
	var out *wlOutput
	for _, o := range c.conn.outputs {
		if o.bounds() == r {
			out = o
		}
	}
	if out == nil {
		return nil, errors.New("Bildschirm nicht gefunden")
	}
	img, err := c.frame(out)
	if err != nil {
		c.reset()
	}
	return img, err
}

func (c *wlCapture) frame(out *wlOutput) (*image.RGBA, error) {
	w := c.conn
	frame := w.newID()
	var format, width, height, stride, flags uint32
	var haveBuf, bufDone, ready, failed bool
	w.handler[frame] = func(op uint16, d *wlData) {
		switch op {
		case 0:
			format, width, height, stride, haveBuf = d.u32(), d.u32(), d.u32(), d.u32(), true
		case 1:
			flags = d.u32()
		case 2:
			ready = true
		case 3:
			failed = true
		case 6:
			bufDone = true
		}
	}
	w.send(c.manager, 0, wlMsg{}.u(frame).i(c.cursor).u(out.id), -1) // capture_output; cursor=0: ohne Zeiger
	if err := w.waitFor(func() bool { return failed || (haveBuf && (bufDone || c.version < 3)) }); err != nil {
		return nil, err
	}
	if failed || width == 0 || height == 0 || width > 8192 || height > 8192 || stride < width*4 {
		return nil, errors.New("Bildschirmaufnahme abgelehnt")
	}
	if c.buffer == 0 || format != c.fmt_ || width != c.width || height != c.height || stride != c.stride {
		if c.buffer != 0 {
			w.send(c.buffer, 0, nil, -1)
			w.send(c.pool, 1, nil, -1)
			unix.Munmap(c.mem)
			c.mem, c.buffer, c.pool = nil, 0, 0
		}
		size := int(stride * height)
		fd, mem, err := memfd(size)
		if err != nil {
			return nil, err
		}
		c.mem = mem
		c.pool = w.newID()
		w.send(c.shm, 0, wlMsg{}.u(c.pool).i(size), fd)
		unix.Close(fd)
		c.buffer = w.newID()
		w.send(c.pool, 0, wlMsg{}.u(c.buffer).i(0).i(int(width)).i(int(height)).i(int(stride)).u(format), -1)
		c.fmt_, c.width, c.height, c.stride = format, width, height, stride
	}
	w.send(frame, 0, wlMsg{}.u(c.buffer), -1) // copy
	if err := w.waitFor(func() bool { return ready || failed }); err != nil {
		return nil, err
	}
	w.send(frame, 1, nil, -1) // destroy
	if failed {
		return nil, errors.New("Bildschirmaufnahme fehlgeschlagen")
	}
	var bgr bool
	switch format {
	case 0, 1: // ARGB8888, XRGB8888: im Speicher B,G,R,X
		bgr = true
	case 0x34324258, 0x34324241: // XBGR8888, ABGR8888: im Speicher R,G,B,X
	default:
		return nil, fmt.Errorf("unbekanntes Bildformat 0x%x", format)
	}
	img := image.NewRGBA(image.Rect(0, 0, int(width), int(height)))
	for y := 0; y < int(height); y++ {
		sy := y
		if flags&1 != 0 { // auf dem Kopf geliefert
			sy = int(height) - 1 - y
		}
		src := c.mem[sy*int(stride) : sy*int(stride)+int(width)*4]
		dst := img.Pix[y*img.Stride : y*img.Stride+int(width)*4]
		if bgr {
			for x := 0; x < len(src); x += 4 {
				dst[x], dst[x+1], dst[x+2], dst[x+3] = src[x+2], src[x+1], src[x], 255
			}
		} else {
			for x := 0; x < len(src); x += 4 {
				dst[x], dst[x+1], dst[x+2], dst[x+3] = src[x], src[x+1], src[x+2], 255
			}
		}
	}
	return img, nil
}

// ---- Eingabe ----

const (
	wlChars     = 130 // ab diesem Tastencode liegen frei belegte Zeichen
	wlCharSlots = 100
)

// Sondertasten: KeyboardEvent.code -> Linux-Tastencode und Keysym.
var wlKeys = map[string]struct {
	code uint32
	sym  string
}{
	"Escape": {1, "Escape"}, "Backspace": {14, "BackSpace"}, "Tab": {15, "Tab"}, "Enter": {28, "Return"}, "NumpadEnter": {28, "Return"},
	"ControlLeft": {29, "Control_L"}, "ShiftLeft": {42, "Shift_L"}, "ShiftRight": {54, "Shift_R"}, "AltLeft": {56, "Alt_L"},
	"Space": {57, "space"}, "CapsLock": {58, "Caps_Lock"},
	"F1": {59, "F1"}, "F2": {60, "F2"}, "F3": {61, "F3"}, "F4": {62, "F4"}, "F5": {63, "F5"}, "F6": {64, "F6"},
	"F7": {65, "F7"}, "F8": {66, "F8"}, "F9": {67, "F9"}, "F10": {68, "F10"}, "F11": {87, "F11"}, "F12": {88, "F12"},
	"ControlRight": {97, "Control_R"}, "AltRight": {100, "Alt_R"}, "Home": {102, "Home"}, "ArrowUp": {103, "Up"},
	"PageUp": {104, "Prior"}, "ArrowLeft": {105, "Left"}, "ArrowRight": {106, "Right"}, "End": {107, "End"},
	"ArrowDown": {108, "Down"}, "PageDown": {109, "Next"}, "Insert": {110, "Insert"}, "Delete": {111, "Delete"},
	"MetaLeft": {125, "Super_L"}, "MetaRight": {126, "Super_R"}, "ContextMenu": {127, "Menu"},
}

var wlModBits = map[uint32]uint32{42: 1, 54: 1, 29: 4, 97: 4, 56: 8, 100: 8, 125: 64, 126: 64}

// wlKeymap beschreibt die virtuelle Tastatur: Sondertasten plus die zuletzt benötigten Zeichen.
// Zeichen werden als Unicode-Keysym belegt, unabhängig vom Tastaturlayout beider Seiten.
func wlKeymap(chars []rune) string {
	var codes, syms strings.Builder
	add := func(code uint32, sym string) {
		fmt.Fprintf(&codes, "<I%d> = %d;\n", code, code+8)
		fmt.Fprintf(&syms, "key <I%d> {[ %s ]};\n", code, sym)
	}
	seen := map[uint32]bool{}
	for _, k := range wlKeys {
		if !seen[k.code] {
			seen[k.code] = true
			add(k.code, k.sym)
		}
	}
	for i, r := range chars {
		add(uint32(wlChars+i), fmt.Sprintf("U%04X", r))
	}
	return "xkb_keymap {\nxkb_keycodes \"remoteme\" {\nminimum = 8;\nmaximum = 255;\n" + codes.String() + "};\n" +
		"xkb_types \"remoteme\" { include \"complete\" };\nxkb_compatibility \"remoteme\" { include \"complete\" };\n" +
		"xkb_symbols \"remoteme\" {\n" + syms.String() +
		"modifier_map Shift { <I42>, <I54> };\nmodifier_map Control { <I29>, <I97> };\n" +
		"modifier_map Mod1 { <I56>, <I100> };\nmodifier_map Mod4 { <I125>, <I126> };\n};\n};\n"
}

type wlInput struct {
	mu                       sync.Mutex
	conn                     *wlConn
	seat, pointerMgr, kbdMgr uint32
	pointerVersion, kbd      uint32
	pointers                 map[uint32]uint32 // Ausgang -> virtueller Zeiger
	pointer                  uint32            // zuletzt benutzter
	chars                    []rune
	mods                     uint32
	down                     map[uint32]bool
	buttons                  map[uint32]bool
	start                    time.Time
}

func newWaylandInput() Input {
	return &wlInput{down: map[uint32]bool{}, buttons: map[uint32]bool{}, start: time.Now()}
}

func (in *wlInput) now() uint32 { return uint32(time.Since(in.start).Milliseconds()) }

func (in *wlInput) connect() bool {
	if in.conn != nil && in.conn.err == nil {
		return true
	}
	if in.conn != nil {
		in.conn.close()
		in.conn = nil
	}
	conn, err := wlDial()
	if err != nil {
		return false
	}
	seat, _, e1 := conn.bind("wl_seat", 1)
	pm, pv, e2 := conn.bind("zwlr_virtual_pointer_manager_v1", 2)
	km, _, e3 := conn.bind("zwp_virtual_keyboard_manager_v1", 1)
	if e1 != nil || e2 != nil || e3 != nil {
		logOnce("Wayland-Eingabe nicht möglich: ", errors.Join(e1, e2, e3))
		conn.close()
		return false
	}
	in.conn, in.seat, in.pointerMgr, in.pointerVersion, in.kbdMgr = conn, seat, pm, pv, km
	in.pointers, in.pointer, in.chars, in.mods = map[uint32]uint32{}, 0, nil, 0
	in.kbd = conn.newID()
	conn.send(km, 0, wlMsg{}.u(seat).u(in.kbd), -1)
	in.sendKeymap()
	return conn.roundtrip() == nil
}

func (in *wlInput) sendKeymap() {
	text := wlKeymap(in.chars) + "\x00"
	fd, mem, err := memfd(len(text))
	if err != nil {
		return
	}
	copy(mem, text)
	unix.Munmap(mem)
	in.conn.send(in.kbd, 0, wlMsg{}.u(1).u(uint32(len(text))), fd) // Format xkb_v1
	unix.Close(fd)
}

// pointerAt liefert den Zeiger des Bildschirms, der den Punkt enthält, und die Position darin.
func (in *wlInput) pointerAt(x, y int) (uint32, *wlOutput, int, int) {
	var out *wlOutput
	for _, o := range in.conn.outputs {
		if image.Pt(x, y).In(o.bounds()) || out == nil {
			out = o
			if image.Pt(x, y).In(o.bounds()) {
				break
			}
		}
	}
	if out == nil {
		return 0, nil, 0, 0
	}
	p := in.pointers[out.id]
	if p == 0 {
		p = in.conn.newID()
		if in.pointerVersion >= 2 {
			in.conn.send(in.pointerMgr, 2, wlMsg{}.u(in.seat).u(out.id).u(p), -1)
		} else {
			in.conn.send(in.pointerMgr, 0, wlMsg{}.u(in.seat).u(p), -1)
		}
		in.pointers[out.id] = p
	}
	return p, out, max(0, min(x-out.x, out.w-1)), max(0, min(y-out.y, out.h-1))
}

func (in *wlInput) move(x, y int) uint32 {
	p, out, px, py := in.pointerAt(x, y)
	if p == 0 {
		return 0
	}
	in.conn.send(p, 1, wlMsg{}.u(in.now()).u(uint32(px)).u(uint32(py)).u(uint32(out.w)).u(uint32(out.h)), -1)
	in.conn.send(p, 4, nil, -1) // frame
	in.pointer = p
	return p
}

func (in *wlInput) Move(x, y int) {
	in.mu.Lock()
	defer in.mu.Unlock()
	if in.connect() {
		in.move(x, y)
		in.conn.roundtrip()
	}
}

func (in *wlInput) button(p, code uint32, down bool) {
	state := uint32(0)
	if down {
		state = 1
		in.buttons[code] = true
	} else {
		delete(in.buttons, code)
	}
	in.conn.send(p, 2, wlMsg{}.u(in.now()).u(code).u(state), -1)
	in.conn.send(p, 4, nil, -1)
}

func (in *wlInput) Button(b int, down bool, x, y int) {
	if b < 0 || b > 2 {
		return
	}
	in.mu.Lock()
	defer in.mu.Unlock()
	if !in.connect() {
		return
	}
	if p := in.move(x, y); p != 0 {
		in.button(p, []uint32{0x110, 0x112, 0x111}[b], down) // links, mitte, rechts
		in.conn.roundtrip()
	}
}

func (in *wlInput) Wheel(dx, dy float64) {
	in.mu.Lock()
	defer in.mu.Unlock()
	if !in.connect() || in.pointer == 0 {
		return
	}
	for axis, v := range []float64{dy, dx} { // 0 = senkrecht, 1 = waagrecht
		steps := int(v)
		if steps == 0 {
			continue
		}
		in.conn.send(in.pointer, 5, wlMsg{}.u(0), -1) // Quelle: Mausrad
		in.conn.send(in.pointer, 7, wlMsg{}.u(in.now()).u(uint32(axis)).i(steps*15*256).i(steps), -1)
	}
	in.conn.send(in.pointer, 4, nil, -1)
	in.conn.roundtrip()
}

func (in *wlInput) key(code uint32, down bool) {
	state := uint32(0)
	if down {
		state = 1
		in.down[code] = true
	} else {
		delete(in.down, code)
	}
	in.conn.send(in.kbd, 1, wlMsg{}.u(in.now()).u(code).u(state), -1)
	if bit, ok := wlModBits[code]; ok {
		if down {
			in.mods |= bit
		} else {
			in.mods &^= bit
		}
		in.modifiers(in.mods)
	}
}

func (in *wlInput) modifiers(m uint32) { in.conn.send(in.kbd, 2, wlMsg{}.u(m).u(0).u(0).u(0), -1) }

// charCode belegt bei Bedarf eine freie Taste mit dem Zeichen.
func (in *wlInput) charCode(r rune) uint32 {
	for i, c := range in.chars {
		if c == r {
			return uint32(wlChars + i)
		}
	}
	if len(in.chars) >= wlCharSlots {
		in.chars = nil
	}
	in.chars = append(in.chars, r)
	in.sendKeymap()
	in.modifiers(in.mods)
	return uint32(wlChars + len(in.chars) - 1)
}

func (in *wlInput) Key(code, key string, down bool, shortcut bool) {
	in.mu.Lock()
	defer in.mu.Unlock()
	if !in.connect() || key == "AltGraph" {
		return
	}
	r, single := singleRune(key)
	letter := single && (r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9')
	switch {
	case single && (!shortcut || (!letter && in.mods&(4|64) == 0)):
		// Zeichen tippen; Sonderzeichen, die beim Steuernden Alt/AltGr brauchen, ohne Zusatztasten.
		if down {
			c := in.charCode(r)
			if in.mods&(8) != 0 {
				in.modifiers(0)
			}
			in.key(c, true)
			in.key(c, false)
			in.modifiers(in.mods)
		}
	case single: // Tastenkombination (Strg+C ...): das Zeichen mit gehaltenen Zusatztasten
		in.key(in.charCode(r), down)
	default:
		if k, ok := wlKeys[code]; ok {
			in.key(k.code, down)
		}
	}
	in.conn.roundtrip()
}

func (in *wlInput) ReleaseAll() {
	in.mu.Lock()
	defer in.mu.Unlock()
	if in.conn == nil || in.conn.err != nil {
		in.down, in.buttons = map[uint32]bool{}, map[uint32]bool{}
		return
	}
	for code := range in.down {
		in.key(code, false)
	}
	for code := range in.buttons {
		if in.pointer != 0 {
			in.button(in.pointer, code, false)
		}
	}
	in.mods = 0
	in.modifiers(0)
	in.conn.roundtrip()
}
