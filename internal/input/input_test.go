package input

import "testing"

func TestLookupKeysym(t *testing.T) {
	tests := []struct {
		name   string
		want   uint32
		wantOK bool
	}{
		{name: "escape", want: KeysymEscape, wantOK: true},
		{name: "ESC", want: KeysymEscape, wantOK: true},
		{name: "ctrl", want: KeysymControlL, wantOK: true},
		{name: "Control", want: KeysymControlL, wantOK: true},
		{name: "Shift", want: KeysymShiftL, wantOK: true},
		{name: "alt", want: KeysymAltL, wantOK: true},
		{name: "super", want: KeysymSuperL, wantOK: true},
		{name: "enter", want: KeysymReturn, wantOK: true},
		{name: "tab", want: KeysymTab, wantOK: true},
		{name: "space", want: KeysymSpace, wantOK: true},
		{name: "F1", want: KeysymF1, wantOK: true},
		{name: "f12", want: KeysymF1 + 11, wantOK: true},
		{name: "m", want: 'm', wantOK: true},
		{name: "M", want: 'M', wantOK: true},
		{name: "5", want: '5', wantOK: true},
		{name: "", want: 0, wantOK: false},
		{name: "unknown_key_name", want: 0, wantOK: false},
	}

	for _, tc := range tests {
		got, ok := LookupKeysym(tc.name)
		if ok != tc.wantOK || got != tc.want {
			t.Errorf("LookupKeysym(%q) = (0x%x, %v), want (0x%x, %v)", tc.name, got, ok, tc.want, tc.wantOK)
		}
	}
}

func TestRuneToKeysym(t *testing.T) {
	tests := []struct {
		r      rune
		want   uint32
		wantOK bool
	}{
		{r: 'a', want: 'a', wantOK: true},
		{r: '\n', want: KeysymReturn, wantOK: true},
		{r: '\t', want: KeysymTab, wantOK: true},
		{r: '\b', want: KeysymBackSpace, wantOK: true},
		{r: '€', want: 0x01000000 | uint32('€'), wantOK: true},
		{r: 0, want: 0, wantOK: false},
	}

	for _, tc := range tests {
		got, ok := RuneToKeysym(tc.r)
		if ok != tc.wantOK || got != tc.want {
			t.Errorf("RuneToKeysym(%q) = (0x%x, %v), want (0x%x, %v)", tc.r, got, ok, tc.want, tc.wantOK)
		}
	}
}
