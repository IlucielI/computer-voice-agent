package input

import (
	"strings"
	"unicode"
)

// Common X11 keysym constants.
const (
	KeysymBackSpace = 0xff08
	KeysymTab       = 0xff09
	KeysymReturn    = 0xff0d
	KeysymEscape    = 0xff1b
	KeysymDelete    = 0xffff
	KeysymHome      = 0xff50
	KeysymLeft      = 0xff51
	KeysymUp        = 0xff52
	KeysymRight     = 0xff53
	KeysymDown      = 0xff54
	KeysymPageUp    = 0xff55
	KeysymPageDown  = 0xff56
	KeysymEnd       = 0xff57
	KeysymSpace     = 0x0020

	KeysymShiftL   = 0xffe1
	KeysymShiftR   = 0xffe2
	KeysymControlL = 0xffe3
	KeysymControlR = 0xffe4
	KeysymAltL     = 0xffe9
	KeysymAltR     = 0xffea
	KeysymSuperL   = 0xffeb
	KeysymSuperR   = 0xffec

	KeysymF1 = 0xffbe
)

var namedKeysyms = map[string]uint32{
	"backspace": KeysymBackSpace,
	"tab":       KeysymTab,
	"enter":     KeysymReturn,
	"return":    KeysymReturn,
	"esc":       KeysymEscape,
	"escape":    KeysymEscape,
	"del":       KeysymDelete,
	"delete":    KeysymDelete,
	"home":      KeysymHome,
	"left":      KeysymLeft,
	"up":        KeysymUp,
	"right":     KeysymRight,
	"down":      KeysymDown,
	"pageup":    KeysymPageUp,
	"page_up":   KeysymPageUp,
	"pgup":      KeysymPageUp,
	"pagedown":  KeysymPageDown,
	"page_down": KeysymPageDown,
	"pgdn":      KeysymPageDown,
	"end":       KeysymEnd,
	"space":     KeysymSpace,
	"shift":     KeysymShiftL,
	"shift_l":   KeysymShiftL,
	"shift_r":   KeysymShiftR,
	"ctrl":      KeysymControlL,
	"control":   KeysymControlL,
	"ctrl_l":    KeysymControlL,
	"ctrl_r":    KeysymControlR,
	"alt":       KeysymAltL,
	"alt_l":     KeysymAltL,
	"alt_r":     KeysymAltR,
	"super":     KeysymSuperL,
	"win":       KeysymSuperL,
	"meta":      KeysymSuperL,
	"super_l":   KeysymSuperL,
	"super_r":   KeysymSuperR,
	"f1":        KeysymF1,
	"f2":        KeysymF1 + 1,
	"f3":        KeysymF1 + 2,
	"f4":        KeysymF1 + 3,
	"f5":        KeysymF1 + 4,
	"f6":        KeysymF1 + 5,
	"f7":        KeysymF1 + 6,
	"f8":        KeysymF1 + 7,
	"f9":        KeysymF1 + 8,
	"f10":       KeysymF1 + 9,
	"f11":       KeysymF1 + 10,
	"f12":       KeysymF1 + 11,
}

// LookupKeysym resolves a human-readable key name (e.g. "ctrl", "Escape", "a", "F5")
// to its X11 keysym value.
func LookupKeysym(name string) (uint32, bool) {
	norm := strings.ToLower(strings.TrimSpace(name))
	if norm == "" {
		return 0, false
	}
	if sym, ok := namedKeysyms[norm]; ok {
		return sym, true
	}

	runes := []rune(strings.TrimSpace(name))
	if len(runes) == 1 {
		return RuneToKeysym(runes[0])
	}
	return 0, false
}

// RuneToKeysym converts a single Unicode rune to its X11 keysym.
func RuneToKeysym(r rune) (uint32, bool) {
	switch r {
	case '\n', '\r':
		return KeysymReturn, true
	case '\t':
		return KeysymTab, true
	case '\b':
		return KeysymBackSpace, true
	}

	if r >= 0x0020 && r <= 0x00ff {
		return uint32(r), true
	}
	if unicode.IsPrint(r) && r > 0 {
		return 0x01000000 | uint32(r), true
	}
	return 0, false
}
