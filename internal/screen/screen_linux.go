//go:build linux

package screen

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
	"github.com/kbinani/screenshot"

	"github.com/IlucielI/computer-voice-agent/internal/constants"
)

const (
	atspiMaxDepth     = 5
	atspiMaxElements  = 100
	atspiStateActive  = uint32(1) << 1
	atspiStateFocused = uint32(1) << 12
	clipboardTimeout  = 500 * time.Millisecond
)

// X11Capturer captures the active X11 monitor into in-memory downscaled PNGs.
type X11Capturer struct {
	maxWidth int
}

// NewX11Capturer creates a new X11Capturer with the default 1280px max width.
func NewX11Capturer() *X11Capturer {
	return &X11Capturer{
		maxWidth: constants.DefaultScreenshotMaxWidth,
	}
}

// CapturePNG captures the active monitor and returns an in-memory downscaled PNG.
func (c *X11Capturer) CapturePNG(ctx context.Context) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	bounds, err := activeMonitorBounds()
	if err != nil {
		return nil, err
	}

	img, err := screenshot.CaptureRect(bounds)
	if err != nil {
		return nil, fmt.Errorf("screen: capture rect %v: %w", bounds, err)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	maxW := c.maxWidth
	if maxW <= 0 {
		maxW = constants.DefaultScreenshotMaxWidth
	}
	scaled := DownscaleImage(img, maxW)
	return EncodePNG(scaled)
}

// HasChanged returns true if two PNG frames differ perceptually.
func (c *X11Capturer) HasChanged(prev, curr []byte) bool {
	return HasChanged(prev, curr)
}

func activeMonitorBounds() (image.Rectangle, error) {
	numDisplays := screenshot.NumActiveDisplays()
	if numDisplays <= 0 {
		return image.Rectangle{}, errors.New("screen: no active displays found")
	}
	if numDisplays == 1 {
		return screenshot.GetDisplayBounds(0), nil
	}

	px, py, ok := activePointerPosition()
	if !ok {
		return screenshot.GetDisplayBounds(0), nil
	}

	pt := image.Pt(px, py)
	for i := 0; i < numDisplays; i++ {
		b := screenshot.GetDisplayBounds(i)
		if pt.In(b) {
			return b, nil
		}
	}
	return screenshot.GetDisplayBounds(0), nil
}

func activePointerPosition() (int, int, bool) {
	conn, err := xgb.NewConn()
	if err != nil {
		return 0, 0, false
	}
	defer conn.Close()

	root := xproto.Setup(conn).DefaultScreen(conn).Root
	reply, err := xproto.QueryPointer(conn, root).Reply()
	if err != nil {
		return 0, 0, false
	}
	return int(reply.RootX), int(reply.RootY), true
}

// ATSPIReader reads focused UI elements via AT-SPI D-Bus and window/clipboard context via X11.
type ATSPIReader struct{}

// NewATSPIReader creates a new ATSPIReader.
func NewATSPIReader() *ATSPIReader {
	return &ATSPIReader{}
}

// FocusedElements queries AT-SPI over D-Bus for interactive UI elements.
func (r *ATSPIReader) FocusedElements(ctx context.Context) ([]Element, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	conn, err := dialATSPIBus(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = conn.Close() }()

	activeWin, _ := r.ActiveWindow(ctx)
	var elements []Element
	rootObj := conn.Object(constants.ATSPIRegistryName, dbus.ObjectPath(constants.ATSPIRootPath))
	r.collectElements(ctx, conn, rootObj, 0, activeWin, &elements)
	return elements, nil
}

func dialATSPIBus(ctx context.Context) (*dbus.Conn, error) {
	sessionBus, err := dbus.SessionBus()
	if err != nil {
		return nil, fmt.Errorf("screen: connect session dbus: %w", err)
	}

	busObj := sessionBus.Object(constants.ATSPIBusName, dbus.ObjectPath(constants.ATSPIBusPath))
	var addr string
	call := busObj.CallWithContext(ctx, constants.ATSPIBusName+".GetAddress", 0)
	if call.Err != nil {
		return nil, fmt.Errorf("screen: get a11y bus address: %w", call.Err)
	}
	if err := call.Store(&addr); err != nil {
		return nil, fmt.Errorf("screen: decode a11y bus address: %w", err)
	}

	a11yConn, err := dbus.Dial(addr)
	if err != nil {
		return nil, fmt.Errorf("screen: dial a11y bus: %w", err)
	}
	if err := a11yConn.Auth(nil); err != nil {
		_ = a11yConn.Close()
		return nil, fmt.Errorf("screen: auth a11y bus: %w", err)
	}
	if err := a11yConn.Hello(); err != nil {
		_ = a11yConn.Close()
		return nil, fmt.Errorf("screen: hello a11y bus: %w", err)
	}
	return a11yConn, nil
}

type atspiRef struct {
	Service string
	Path    dbus.ObjectPath
}

func (r *ATSPIReader) collectElements(
	ctx context.Context,
	conn *dbus.Conn,
	obj dbus.BusObject,
	depth int,
	activeWin string,
	out *[]Element,
) {
	if ctx.Err() != nil || depth > atspiMaxDepth || len(*out) >= atspiMaxElements {
		return
	}
	if depth == 2 && !isWindowFocused(ctx, obj, activeWin) {
		return
	}

	if depth > 0 {
		if el, ok := readATSPIElement(ctx, obj); ok {
			*out = append(*out, el)
		}
	}

	children, err := getATSPIChildren(ctx, obj)
	if err != nil {
		return
	}

	for _, child := range children {
		if ctx.Err() != nil || len(*out) >= atspiMaxElements {
			return
		}
		if child.Service == "" || child.Path == "" {
			continue
		}
		childObj := conn.Object(child.Service, child.Path)
		r.collectElements(ctx, conn, childObj, depth+1, activeWin, out)
	}
}

func isWindowFocused(ctx context.Context, obj dbus.BusObject, activeWin string) bool {
	var states []uint32
	if call := obj.CallWithContext(ctx, constants.ATSPIAccessibleInterface+".GetState", 0); call.Err == nil {
		if err := call.Store(&states); err == nil && len(states) > 0 {
			if (states[0] & (atspiStateActive | atspiStateFocused)) != 0 {
				return true
			}
		}
	}

	if activeWin == "" {
		return false
	}
	prop, err := obj.GetProperty(constants.ATSPIPropName)
	if err != nil {
		return false
	}
	name, ok := prop.Value().(string)
	return ok && name != "" && strings.Contains(activeWin, name)
}

func readATSPIElement(ctx context.Context, obj dbus.BusObject) (Element, bool) {
	var role string
	if call := obj.CallWithContext(ctx, constants.ATSPIAccessibleInterface+".GetRoleName", 0); call.Err == nil {
		_ = call.Store(&role)
	}

	var name string
	if prop, err := obj.GetProperty(constants.ATSPIPropName); err == nil {
		if s, ok := prop.Value().(string); ok {
			name = s
		}
	}

	var rect [4]int32
	if call := obj.CallWithContext(ctx, constants.ATSPIComponentInterface+".GetExtents", 0, uint32(0)); call.Err == nil {
		_ = call.Store(&rect)
	}

	if rect[2] <= 0 || rect[3] <= 0 || (name == "" && role == "") {
		return Element{}, false
	}

	return Element{
		Role:   role,
		Name:   name,
		X:      int(rect[0]),
		Y:      int(rect[1]),
		Width:  int(rect[2]),
		Height: int(rect[3]),
	}, true
}

func getATSPIChildren(ctx context.Context, obj dbus.BusObject) ([]atspiRef, error) {
	prop, err := obj.GetProperty(constants.ATSPIPropChildCount)
	if err != nil {
		return nil, err
	}
	count, ok := prop.Value().(int32)
	if !ok || count <= 0 {
		return nil, nil
	}

	limit := count
	if limit > atspiMaxElements {
		limit = atspiMaxElements
	}

	children := make([]atspiRef, 0, int(limit))
	for i := int32(0); i < limit; i++ {
		if ctx.Err() != nil {
			break
		}
		call := obj.CallWithContext(ctx, constants.ATSPIAccessibleInterface+".GetChildAtIndex", 0, i)
		if call.Err != nil {
			continue
		}
		var ref atspiRef
		if err := call.Store(&ref); err == nil {
			children = append(children, ref)
		}
	}
	return children, nil
}

// ActiveWindow returns the active X11 window's application class and title.
func (r *ATSPIReader) ActiveWindow(ctx context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}

	conn, err := xgb.NewConn()
	if err != nil {
		return "", fmt.Errorf("screen: connect x11: %w", err)
	}
	defer conn.Close()

	root := xproto.Setup(conn).DefaultScreen(conn).Root
	winID, err := getActiveWindowID(conn, root)
	if err != nil {
		return "", err
	}
	if winID == 0 {
		return "", nil
	}

	title := getWindowTitle(conn, winID)
	appClass := getWindowClass(conn, winID)

	if appClass != "" && title != "" {
		return appClass + " - " + title, nil
	}
	if title != "" {
		return title, nil
	}
	return appClass, nil
}

func getActiveWindowID(conn *xgb.Conn, root xproto.Window) (xproto.Window, error) {
	atom, err := internAtom(conn, constants.AtomNetActiveWindow)
	if err != nil {
		return 0, err
	}

	reply, err := xproto.GetProperty(conn, false, root, atom, xproto.AtomWindow, 0, 1).Reply()
	if err != nil {
		return 0, fmt.Errorf("screen: get _NET_ACTIVE_WINDOW: %w", err)
	}
	if len(reply.Value) < 4 {
		return 0, nil
	}
	return xproto.Window(binary.LittleEndian.Uint32(reply.Value[:4])), nil
}

func getWindowTitle(conn *xgb.Conn, win xproto.Window) string {
	netWMName, err := internAtom(conn, constants.AtomNetWMName)
	utf8Atom, utf8Err := internAtom(conn, constants.AtomUTF8String)
	if err == nil && utf8Err == nil {
		if title := readStringProperty(conn, win, netWMName, utf8Atom); title != "" {
			return title
		}
	}

	wmName, err := internAtom(conn, constants.AtomWMName)
	if err != nil {
		return ""
	}
	return readStringProperty(conn, win, wmName, xproto.AtomString)
}

func getWindowClass(conn *xgb.Conn, win xproto.Window) string {
	wmClass, err := internAtom(conn, constants.AtomWMClass)
	if err != nil {
		return ""
	}
	raw := readStringProperty(conn, win, wmClass, xproto.AtomString)
	parts := strings.Split(raw, "\x00")
	if len(parts) >= 2 && parts[1] != "" {
		return parts[1]
	}
	if len(parts) >= 1 {
		return parts[0]
	}
	return ""
}

func readStringProperty(conn *xgb.Conn, win xproto.Window, prop, propType xproto.Atom) string {
	reply, err := xproto.GetProperty(conn, false, win, prop, propType, 0, 1024).Reply()
	if err != nil || reply.ValueLen == 0 {
		return ""
	}
	return strings.TrimRight(string(reply.Value), "\x00")
}

// ClipboardText reads text from the X11 CLIPBOARD (falling back to PRIMARY).
func (r *ATSPIReader) ClipboardText(ctx context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}

	text, err := readX11Selection(ctx, constants.AtomClipboard)
	if err == nil && text != "" {
		return text, nil
	}
	return readX11Selection(ctx, constants.AtomPrimary)
}

func readX11Selection(ctx context.Context, selectionName string) (string, error) {
	conn, err := xgb.NewConn()
	if err != nil {
		return "", fmt.Errorf("screen: connect x11 for clipboard: %w", err)
	}
	var closeOnce sync.Once
	closeConn := func() {
		closeOnce.Do(func() { conn.Close() })
	}
	defer closeConn()

	screen := xproto.Setup(conn).DefaultScreen(conn)
	win, err := xproto.NewWindowId(conn)
	if err != nil {
		return "", err
	}
	err = xproto.CreateWindowChecked(
		conn, 0, win, screen.Root,
		0, 0, 1, 1, 0,
		xproto.WindowClassInputOnly, screen.RootVisual, 0, nil,
	).Check()
	if err != nil {
		return "", fmt.Errorf("screen: create clipboard window: %w", err)
	}
	defer func() { _ = xproto.DestroyWindowChecked(conn, win).Check() }()

	selAtom, err := internAtom(conn, selectionName)
	if err != nil {
		return "", err
	}
	utf8Atom, err := internAtom(conn, constants.AtomUTF8String)
	if err != nil {
		return "", err
	}
	propAtom, err := internAtom(conn, constants.ClipboardPropertyName)
	if err != nil {
		return "", err
	}

	xproto.ConvertSelection(conn, win, selAtom, utf8Atom, propAtom, xproto.TimeCurrentTime)
	conn.Sync()

	notify, err := waitSelectionNotify(ctx, conn, closeConn)
	if err != nil || notify.Property == 0 {
		return "", err
	}

	reply, err := xproto.GetProperty(conn, true, win, propAtom, xproto.GetPropertyTypeAny, 0, 1024*1024).Reply()
	if err != nil {
		return "", err
	}
	return string(reply.Value), nil
}

func waitSelectionNotify(ctx context.Context, conn *xgb.Conn, closeConn func()) (xproto.SelectionNotifyEvent, error) {
	deadline := time.NewTimer(clipboardTimeout)
	defer deadline.Stop()

	type evResult struct {
		ev  xgb.Event
		err error
	}
	ch := make(chan evResult, 1)

	go func() {
		for {
			ev, err := conn.WaitForEvent()
			if err != nil || ev == nil {
				ch <- evResult{err: err}
				return
			}
			if _, ok := ev.(xproto.SelectionNotifyEvent); ok {
				ch <- evResult{ev: ev}
				return
			}
		}
	}()

	select {
	case <-ctx.Done():
		closeConn()
		<-ch
		return xproto.SelectionNotifyEvent{}, ctx.Err()
	case <-deadline.C:
		closeConn()
		<-ch
		return xproto.SelectionNotifyEvent{}, errors.New("screen: clipboard selection timeout")
	case res := <-ch:
		if res.err != nil {
			return xproto.SelectionNotifyEvent{}, res.err
		}
		notify, ok := res.ev.(xproto.SelectionNotifyEvent)
		if !ok {
			return xproto.SelectionNotifyEvent{}, errors.New("screen: unexpected selection event")
		}
		return notify, nil
	}
}

func internAtom(conn *xgb.Conn, name string) (xproto.Atom, error) {
	if len(name) > math.MaxUint16 {
		return 0, fmt.Errorf("screen: atom name %q too long", name)
	}
	reply, err := xproto.InternAtom(conn, false, uint16(len(name)), name).Reply() //nolint:gosec // bounded by math.MaxUint16 above
	if err != nil {
		return 0, fmt.Errorf("screen: intern atom %q: %w", name, err)
	}
	return reply.Atom, nil
}
