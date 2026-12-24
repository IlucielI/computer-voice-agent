//go:build linux

package input

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sync"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
	"github.com/jezek/xgb/xtest"
)

type keyMapping struct {
	keycode    xproto.Keycode
	needsShift bool
}

// X11Controller simulates mouse and keyboard events via pure-Go xgb + XTest.
type X11Controller struct {
	mu      sync.Mutex
	conn    *xgb.Conn
	root    xproto.Window
	keyMap  map[uint32]keyMapping
	shiftKC xproto.Keycode
}

// NewX11Controller connects to the X11 display, initializes XTest, and loads the keyboard mapping.
func NewX11Controller() (*X11Controller, error) {
	conn, err := xgb.NewConn()
	if err != nil {
		return nil, fmt.Errorf("input: connect x11: %w", err)
	}
	if err := xtest.Init(conn); err != nil {
		conn.Close()
		return nil, fmt.Errorf("input: init xtest: %w", err)
	}

	root := xproto.Setup(conn).DefaultScreen(conn).Root
	keyMap, err := loadKeyboardMapping(conn)
	if err != nil {
		conn.Close()
		return nil, err
	}

	shiftKC := keyMap[KeysymShiftL].keycode
	return &X11Controller{
		conn:    conn,
		root:    root,
		keyMap:  keyMap,
		shiftKC: shiftKC,
	}, nil
}

// Close closes the underlying X11 connection.
func (c *X11Controller) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.conn != nil {
		c.conn.Close()
		c.conn = nil
	}
	return nil
}

// Click moves the pointer to (x, y) and performs a left mouse click.
func (c *X11Controller) Click(ctx context.Context, x, y int) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if c.conn == nil {
		return errors.New("input: x11 connection closed")
	}

	rx, ry := clampInt16(x), clampInt16(y)
	xtest.FakeInput(c.conn, xproto.MotionNotify, 0, xproto.TimeCurrentTime, c.root, rx, ry, 0)
	xtest.FakeInput(c.conn, xproto.ButtonPress, 1, xproto.TimeCurrentTime, c.root, 0, 0, 0)
	xtest.FakeInput(c.conn, xproto.ButtonRelease, 1, xproto.TimeCurrentTime, c.root, 0, 0, 0)
	c.conn.Sync()
	return nil
}

// TypeText types a UTF-8 string rune by rune via XTest, aborting if ctx is canceled.
func (c *X11Controller) TypeText(ctx context.Context, text string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.conn == nil {
		return errors.New("input: x11 connection closed")
	}

	for _, r := range text {
		if err := ctx.Err(); err != nil {
			return err
		}
		sym, ok := RuneToKeysym(r)
		if !ok {
			continue
		}
		km, found := c.keyMap[sym]
		if !found {
			continue
		}
		c.tapKey(km)
	}
	c.conn.Sync()
	return nil
}

// Hotkey presses and releases a key combination (e.g. "Ctrl", "Shift", "M").
func (c *X11Controller) Hotkey(ctx context.Context, keys ...string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(keys) == 0 {
		return nil
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if c.conn == nil {
		return errors.New("input: x11 connection closed")
	}

	codes := make([]xproto.Keycode, 0, len(keys))
	for _, k := range keys {
		sym, ok := LookupKeysym(k)
		if !ok {
			return fmt.Errorf("input: unknown key %q", k)
		}
		km, found := c.keyMap[sym]
		if !found {
			return fmt.Errorf("input: key %q not mapped in current X11 keymap", k)
		}
		codes = append(codes, km.keycode)
	}

	for i, kc := range codes {
		if err := ctx.Err(); err != nil {
			c.releaseKeysReverse(codes[:i])
			c.conn.Sync()
			return err
		}
		xtest.FakeInput(c.conn, xproto.KeyPress, byte(kc), xproto.TimeCurrentTime, c.root, 0, 0, 0)
	}
	c.releaseKeysReverse(codes)
	c.conn.Sync()
	return nil
}

// Scroll simulates mouse wheel scrolling along dx (horizontal) and dy (vertical).
func (c *X11Controller) Scroll(ctx context.Context, dx, dy int) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if c.conn == nil {
		return errors.New("input: x11 connection closed")
	}

	if err := c.scrollAxis(ctx, dy, 4, 5); err != nil {
		return err
	}
	if err := c.scrollAxis(ctx, dx, 7, 6); err != nil {
		return err
	}
	c.conn.Sync()
	return nil
}

func (c *X11Controller) scrollAxis(ctx context.Context, delta int, posBtn, negBtn byte) error {
	if delta == 0 {
		return nil
	}
	btn := posBtn
	steps := delta
	if delta < 0 {
		btn = negBtn
		steps = -delta
	}
	for i := 0; i < steps; i++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		xtest.FakeInput(c.conn, xproto.ButtonPress, btn, xproto.TimeCurrentTime, c.root, 0, 0, 0)
		xtest.FakeInput(c.conn, xproto.ButtonRelease, btn, xproto.TimeCurrentTime, c.root, 0, 0, 0)
	}
	return nil
}

func (c *X11Controller) tapKey(km keyMapping) {
	if km.needsShift && c.shiftKC != 0 {
		xtest.FakeInput(c.conn, xproto.KeyPress, byte(c.shiftKC), xproto.TimeCurrentTime, c.root, 0, 0, 0)
	}
	xtest.FakeInput(c.conn, xproto.KeyPress, byte(km.keycode), xproto.TimeCurrentTime, c.root, 0, 0, 0)
	xtest.FakeInput(c.conn, xproto.KeyRelease, byte(km.keycode), xproto.TimeCurrentTime, c.root, 0, 0, 0)
	if km.needsShift && c.shiftKC != 0 {
		xtest.FakeInput(c.conn, xproto.KeyRelease, byte(c.shiftKC), xproto.TimeCurrentTime, c.root, 0, 0, 0)
	}
}

func (c *X11Controller) releaseKeysReverse(codes []xproto.Keycode) {
	for i := len(codes) - 1; i >= 0; i-- {
		xtest.FakeInput(c.conn, xproto.KeyRelease, byte(codes[i]), xproto.TimeCurrentTime, c.root, 0, 0, 0)
	}
}

func loadKeyboardMapping(conn *xgb.Conn) (map[uint32]keyMapping, error) {
	setup := xproto.Setup(conn)
	minKC := setup.MinKeycode
	maxKC := setup.MaxKeycode
	count := byte(maxKC - minKC + 1)

	reply, err := xproto.GetKeyboardMapping(conn, minKC, count).Reply()
	if err != nil {
		return nil, fmt.Errorf("input: get keyboard mapping: %w", err)
	}

	perKC := int(reply.KeysymsPerKeycode)
	if perKC <= 0 {
		return nil, errors.New("input: empty keyboard mapping")
	}

	result := make(map[uint32]keyMapping, int(count)*2)
	for i := 0; i < int(count); i++ {
		kc := xproto.Keycode(int(minKC) + i)
		base := i * perKC
		if base >= len(reply.Keysyms) {
			break
		}
		unshifted := uint32(reply.Keysyms[base])
		if unshifted != 0 {
			if _, exists := result[unshifted]; !exists {
				result[unshifted] = keyMapping{keycode: kc, needsShift: false}
			}
		}
		if perKC > 1 && base+1 < len(reply.Keysyms) {
			shifted := uint32(reply.Keysyms[base+1])
			if shifted != 0 {
				if _, exists := result[shifted]; !exists {
					result[shifted] = keyMapping{keycode: kc, needsShift: true}
				}
			}
		}
	}
	return result, nil
}

func clampInt16(v int) int16 {
	if v > math.MaxInt16 {
		return math.MaxInt16
	}
	if v < math.MinInt16 {
		return math.MinInt16
	}
	return int16(v)
}

// X11PanicListener watches global Escape (panic) and Ctrl+Shift+M (mute toggle) via XGrabKey.
type X11PanicListener struct{}

// NewX11PanicListener creates a new X11PanicListener.
func NewX11PanicListener() *X11PanicListener {
	return &X11PanicListener{}
}

// Listen watches for the global Escape panic hotkey until ctx is canceled.
func (l *X11PanicListener) Listen(ctx context.Context, onPanic func()) error {
	return l.ListenWithMute(ctx, onPanic, nil)
}

// ListenWithMute watches for Escape (onPanic) and Ctrl+Shift+M (onMute) until ctx is canceled.
func (l *X11PanicListener) ListenWithMute(ctx context.Context, onPanic, onMute func()) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	conn, err := xgb.NewConn()
	if err != nil {
		return fmt.Errorf("input: connect x11 for panic listener: %w", err)
	}
	var closeOnce sync.Once
	closeConn := func() {
		closeOnce.Do(func() { conn.Close() })
	}
	defer closeConn()

	keyMap, err := loadKeyboardMapping(conn)
	if err != nil {
		return err
	}

	escKM, hasEsc := keyMap[KeysymEscape]
	if !hasEsc {
		return errors.New("input: Escape key not mapped in X11 keymap")
	}

	root := xproto.Setup(conn).DefaultScreen(conn).Root
	if err := grabKeyWithLockMasks(conn, root, 0, escKM.keycode); err != nil {
		return fmt.Errorf("input: grab Escape key: %w", err)
	}

	mKM, hasM := keyMap['m']
	muteMask := uint16(xproto.ModMaskControl | xproto.ModMaskShift)
	if onMute != nil && hasM {
		if err := grabKeyWithLockMasks(conn, root, muteMask, mKM.keycode); err != nil {
			return fmt.Errorf("input: grab Ctrl+Shift+M: %w", err)
		}
	}

	done := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			closeConn()
		case <-done:
		}
	}()

	defer close(done)
	for {
		ev, evErr := conn.WaitForEvent()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if evErr != nil || ev == nil {
			return nil
		}
		kp, ok := ev.(xproto.KeyPressEvent)
		if !ok {
			continue
		}
		if kp.Detail == escKM.keycode && onPanic != nil {
			onPanic()
		}
		if onMute != nil && hasM && kp.Detail == mKM.keycode && (kp.State&muteMask) == muteMask {
			onMute()
		}
	}
}

func grabKeyWithLockMasks(conn *xgb.Conn, root xproto.Window, baseMask uint16, kc xproto.Keycode) error {
	lockMasks := []uint16{
		0,
		xproto.ModMaskLock,
		xproto.ModMask2,
		xproto.ModMaskLock | xproto.ModMask2,
	}
	for _, lm := range lockMasks {
		err := xproto.GrabKeyChecked(
			conn, false, root, baseMask|lm, kc,
			xproto.GrabModeAsync, xproto.GrabModeAsync,
		).Check()
		if err != nil {
			return err
		}
	}
	return nil
}
