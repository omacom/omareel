package bundle

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"os/exec"
	"strings"
	"testing"
)

func testLayout(t *testing.T, layout, variant, options string, numLock bool) *keyLayout {
	t.Helper()
	if _, err := exec.LookPath("xkbcli"); err != nil {
		t.Skip("xkbcli is not installed")
	}
	names := KeyboardNames{
		Name:    "kbd",
		Layout:  layout,
		Variant: variant,
		Options: options,
		NumLock: numLock,
	}
	zero := 0
	names.ActiveLayout = &zero
	result, err := newKeyLayout(Keyboards{Main: names})
	if err != nil {
		t.Fatalf("newKeyLayout(%s/%s/%s): %v", layout, variant, options, err)
	}
	return result
}

func TestKeysymLabels(t *testing.T) {
	cases := map[uint32]string{
		0x61:       "A",
		0xe9:       "É",
		0xdf:       "ß",
		0x20:       "Space",
		0x2c:       ",",
		0xff0d:     "Enter",
		0xff1b:     "Esc",
		0xfe20:     "Tab",
		0xff55:     "Page Up",
		0xff50:     "Home",
		0xffc9:     "F12",
		0xffb7:     "Num 7",
		0xff95:     "Num Home",
		0xff8d:     "Num Enter",
		0x1008ff13: "Volume Up",
		0x1008ff1d: "Calculator",
		0xff34:     "Hangul Hanja",
		0xfe52:     "^",
		0xfe5c:     "dead ogonek",
		0xffe4:     "Ctrl",
		0xffeb:     "Super",
		0xfe03:     "AltGr",
		0x06c1:     "А",
		0x07e1:     "Α",
		0x0ce0:     "א",
		0x05c7:     "ا",
		0:          "",
	}
	for keysym, want := range cases {
		if got := keysymLabel(keysym); got != want {
			t.Errorf("keysymLabel(%#x) = %q, want %q", keysym, got, want)
		}
	}
}

func TestKeysymTypingAndModifiers(t *testing.T) {
	for _, keysym := range []uint32{0x61, 0x20, 0xe9, 0xffb1, 0xff80, 0xfe51, 0xfe5c, 0xff20, 0x10020ac} {
		if !keysymIsTyping(keysym) {
			t.Errorf("keysymIsTyping(%#x) = false, want true", keysym)
		}
	}
	for _, keysym := range []uint32{0xffe2, 0xffe5, 0xff7f, 0xfe03, 0xfe08, 0xff7e} {
		if !keysymIsTyping(keysym) {
			t.Errorf("keysymIsTyping(%#x) = false, want true", keysym)
		}
	}
	for _, keysym := range []uint32{0x06c1, 0x07e1, 0x0ce0, 0x05c7, 0x1234} {
		if !keysymIsTyping(keysym) {
			t.Errorf("keysymIsTyping(%#x) = false, want true", keysym)
		}
	}
	for _, keysym := range []uint32{0xff0d, 0xff09, 0xff08, 0xffff, 0xff1b, 0xff95, 0xffbe, 0xffe3, 0xffe9, 0xffeb, 0xfd01, 0x1008ff99, 0} {
		if keysymIsTyping(keysym) {
			t.Errorf("keysymIsTyping(%#x) = true, want false", keysym)
		}
	}
	if got := keysymModifier(0xffe7); got != "alt" {
		t.Errorf("Meta_L modifier = %q, want alt", got)
	}
	if got := keysymModifier(0xffee); got != "meta" {
		t.Errorf("Hyper_R modifier = %q, want meta", got)
	}
	if got := keysymModifier(0xfe03); got != "" {
		t.Errorf("AltGr modifier = %q, want empty", got)
	}
}

func TestLayoutLabelsFollowTheActiveLayout(t *testing.T) {
	fr := testLayout(t, "fr", "", "", true)
	cases := []struct {
		name     string
		code     uint16
		label    string
		typing   bool
		modifier string
	}{
		{"AZERTY Q key is A", 16, "A", true, ""},
		{"AZERTY A key is Q", 30, "Q", true, ""},
		{"AZERTY M key is comma", 50, ",", true, ""},
		{"AZERTY 1 key is ampersand", 2, "&", true, ""},
		{"dead circumflex is typing", 26, "^", true, ""},
		{"Right Alt is AltGr", 100, "AltGr", true, ""},
		{"Left Ctrl stays Ctrl", 29, "Ctrl", false, "ctrl"},
		{"Enter is Enter", 28, "Enter", false, ""},
		{"Space is Space", 57, "Space", true, ""},
		{"Keypad 7 with NumLock is 7", 71, "Num 7", true, ""},
		{"Volume Up", 115, "Volume Up", false, ""},
	}
	for _, test := range cases {
		label, typing, modifier, ok := fr.key(test.code)
		if !ok || label != test.label || typing != test.typing || modifier != test.modifier {
			t.Errorf("%s: key(%d) = (%q, %t, %q, %t), want (%q, %t, %q, true)",
				test.name, test.code, label, typing, modifier, ok, test.label, test.typing, test.modifier)
		}
	}
	noNum := testLayout(t, "fr", "", "", false)
	if label, _, _, _ := noNum.key(71); label != "Num Home" {
		t.Errorf("Keypad 7 without NumLock label = %q, want Num Home", label)
	}

	us := testLayout(t, "us", "", "", true)
	if label, typing, modifier, ok := us.key(16); !ok || label != "Q" || !typing || modifier != "" {
		t.Errorf("US Q = (%q, %t, %q, %t), want Q, true, empty, true", label, typing, modifier, ok)
	}
	if label, _, modifier, _ := us.key(100); label != "Alt" || modifier != "alt" {
		t.Errorf("US Right Alt = (%q, %q), want Alt, alt", label, modifier)
	}

	nocaps := testLayout(t, "us", "", "ctrl:nocaps", false)
	if label, typing, modifier, _ := nocaps.key(58); label != "Ctrl" || typing || modifier != "ctrl" {
		t.Errorf("ctrl:nocaps Caps Lock = (%q, %t, %q), want Ctrl, false, ctrl", label, typing, modifier)
	}
	composeCaps := testLayout(t, "us", "", "compose:caps", false)
	if label, typing, modifier, _ := composeCaps.key(58); label != "Compose" || !typing || modifier != "" {
		t.Errorf("compose:caps Caps Lock = (%q, %t, %q), want Compose, true, empty", label, typing, modifier)
	}
}

func TestResolveBindsBySymParsesTheHyprlandOption(t *testing.T) {
	if !parseResolveBindsBySym([]byte(`{"option":"input:resolve_binds_by_sym","bool":true,"set":false}`)) {
		t.Fatal("resolve_binds_by_sym true did not parse")
	}
	if parseResolveBindsBySym([]byte(`{"option":"input:resolve_binds_by_sym","bool":false,"set":true}`)) {
		t.Fatal("resolve_binds_by_sym false parsed as true")
	}
	if parseResolveBindsBySym([]byte(`not json`)) {
		t.Fatal("invalid option JSON parsed as true")
	}
}

func TestShortcutSymbolsMatchHyprlandResolution(t *testing.T) {
	if _, err := exec.LookPath("xkbcli"); err != nil {
		t.Skip("xkbcli is not installed")
	}
	names := KeyboardNames{Name: "kbd", Layout: "us,ru"}
	active := 1
	names.ActiveLayout = &active
	layout, err := newKeyLayout(Keyboards{Main: names})
	if err != nil {
		t.Fatal(err)
	}
	set := &shortcutBinds{byName: map[bindName]bool{{mask: 64, name: "r"}: true}}
	if !set.allows(layout, 19, 64) {
		t.Error("the default static translation keymap should still match US R while Russian is active")
	}
	layout.resolveBySym = true
	if set.allows(layout, 19, 64) {
		t.Error("resolve_binds_by_sym should check the active Russian symbol instead of US R")
	}
	layout.activeGroup = 0
	if !set.allows(layout, 19, 64) {
		t.Error("resolve_binds_by_sym should match US R when the active group is US")
	}
	exclam := &shortcutBinds{byName: map[bindName]bool{{mask: 65, name: "exclam"}: true}}
	if got := layout.shortcutSymbol(2); got != "1" {
		t.Errorf("US 1 key symbol = %q, want 1", got)
	}
	if exclam.allows(layout, 2, 65) {
		t.Error("a key-name bind must match the resolved base symbol, not another level")
	}
}

func TestCombinedLayoutsAndSwitches(t *testing.T) {
	if _, err := exec.LookPath("xkbcli"); err != nil {
		t.Skip("xkbcli is not installed")
	}
	names := KeyboardNames{Name: "kbd", Layout: "us,fr"}
	layout, err := newKeyLayout(Keyboards{Main: names})
	if err != nil {
		t.Fatal(err)
	}
	if label, _, _, _ := layout.key(16); label != "Q" {
		t.Errorf("initial Q = %q, want Q", label)
	}
	if !layout.followKeyboardLayout("kbd", "French") {
		t.Fatal("could not switch the main keyboard to French")
	}
	if label, _, _, _ := layout.key(16); label != "A" {
		t.Errorf("French Q = %q, want A", label)
	}
	if layout.followKeyboardLayout("other", "English (US)") {
		t.Fatal("another keyboard changed the main labels")
	}
	if label, _, _, _ := layout.key(16); label != "A" {
		t.Errorf("other keyboard changed Q to %q, want A", label)
	}
	if !layout.followKeyboardLayout("kbd", "English (US)") {
		t.Fatal("could not switch the main keyboard back to US")
	}
	if label, _, _, _ := layout.key(16); label != "Q" {
		t.Errorf("US Q = %q, want Q", label)
	}

	active := 1
	names.ActiveLayout = &active
	activeOne, err := newKeyLayout(Keyboards{Main: names})
	if err != nil {
		t.Fatal(err)
	}
	if label, _, _, _ := activeOne.key(16); label != "A" {
		t.Errorf("active_layout_index 1 Q = %q, want A", label)
	}
	invalid := 7
	names.ActiveLayout = &invalid
	invalidIndex, err := newKeyLayout(Keyboards{Main: names})
	if err != nil {
		t.Fatal(err)
	}
	if label, _, _, _ := invalidIndex.key(16); label != "Q" {
		t.Errorf("invalid active_layout_index Q = %q, want Q", label)
	}
	names.ActiveLayout = nil
	names.ActiveKeymap = "French"
	byName, err := newKeyLayout(Keyboards{Main: names})
	if err != nil {
		t.Fatal(err)
	}
	if label, _, _, _ := byName.key(16); label != "A" {
		t.Errorf("active_keymap French Q = %q, want A", label)
	}

	other := Keyboards{
		Main:   KeyboardNames{Name: "us", Layout: "us"},
		Others: []KeyboardNames{{Name: "fr", Layout: "fr"}},
	}
	mixed, err := newKeyLayout(other)
	if err != nil {
		t.Fatal(err)
	}
	if label, typing, modifier, _ := mixed.key(100); label != "Alt" || !typing || modifier != "" {
		t.Errorf("mixed Right Alt = (%q, %t, %q), want Alt, true, empty", label, typing, modifier)
	}
	broken := Keyboards{
		Main:   KeyboardNames{Name: "us", Layout: "us"},
		Others: []KeyboardNames{{Name: "bad", Layout: "no-such-layout"}},
	}
	if _, err := newKeyLayout(broken); err == nil {
		t.Fatal("a broken other keyboard keymap compiled")
	}
}

func TestKeyboardsFromDevicesAndEvents(t *testing.T) {
	devices := []byte(`{"mice": [], "keyboards": [
		{"name": "power-button", "rules": "", "model": "", "layout": "us", "variant": "", "options": "",
		 "active_layout_index": 0, "active_keymap": "English (US)", "capsLock": false, "numLock": false, "main": false},
		{"name": "kbd", "rules": "evdev", "model": "pc105", "layout": "us,fr", "variant": ",azerty",
		 "options": "compose:caps", "active_layout_index": 1, "active_keymap": "French (AZERTY)",
		 "capsLock": true, "numLock": true, "main": true},
		{"name": "sleep-button", "layout": "us", "active_keymap": "English (US)"},
		{"name": "kbd-2", "rules": "evdev", "model": "pc105", "layout": "us,fr", "variant": ",azerty",
		 "options": "compose:caps", "active_layout_index": 0}]}`)
	got, ok := keyboardsFromDevices(devices)
	if !ok {
		t.Fatal("keyboardsFromDevices returned false")
	}
	if got.Main.Name != "kbd" || got.Main.Layout != "us,fr" || got.Main.ActiveLayout == nil ||
		*got.Main.ActiveLayout != 1 || !got.Main.CapsLock || !got.Main.NumLock {
		t.Fatalf("main keyboard = %+v", got.Main)
	}
	if len(got.Others) != 1 || got.Others[0].Name != "power-button" || got.Others[0].Layout != "us" {
		t.Fatalf("other keymaps = %+v, want only the US power-button keyboard", got.Others)
	}
	unmarked := []byte(`{"keyboards": [{"layout": "de", "active_keymap": "German"}, {"layout": "us"}]}`)
	first, ok := keyboardsFromDevices(unmarked)
	if !ok || first.Main.Layout != "de" || first.Main.ActiveKeymap != "German" || len(first.Others) != 1 {
		t.Fatalf("unmarked keyboards = %+v, %t", first, ok)
	}
	if _, ok := keyboardsFromDevices([]byte(`{"keyboards": []}`)); ok {
		t.Fatal("empty keyboard list accepted")
	}
	if _, ok := keyboardsFromDevices([]byte(`not json`)); ok {
		t.Fatal("invalid JSON accepted")
	}

	keyboard, layout, ok := activeLayoutEvent("activelayout>>kbd,English (US, intl., with dead keys)")
	if !ok || keyboard != "kbd" || layout != "English (US, intl., with dead keys)" {
		t.Fatalf("activeLayoutEvent = (%q, %q, %t)", keyboard, layout, ok)
	}
	for _, line := range []string{"activelayoutv2>>kbd,French", "workspace>>2"} {
		if _, _, ok := activeLayoutEvent(line); ok {
			t.Errorf("activeLayoutEvent(%q) accepted", line)
		}
	}
}

func TestKeyboardInfoUsesLayoutAndOmitsFallbackLabel(t *testing.T) {
	layout := testLayout(t, "fr", "", "", true)
	withLayout := &Keyboard{layout: layout}
	info := withLayout.infoFor(16)
	if info.name != "KEY_Q" || info.label != "A" || !info.printable || info.modifier != "" {
		t.Errorf("fr KEY_Q info = %+v, want label A", info)
	}
	fallback := (&Keyboard{}).infoFor(16)
	if fallback.name != "KEY_Q" || fallback.label != "" || !fallback.printable || fallback.modifier != "" {
		t.Errorf("fallback KEY_Q info = %+v, want no stored label", fallback)
	}

	// Ctrl+A on AZERTY: the press is kept with the layout's label and Ctrl held.
	var output bytes.Buffer
	keyboard := &Keyboard{writer: bufio.NewWriter(&output), mods: make(map[string]int), layout: layout}
	dropped := map[uint16]bool{}
	kept := map[uint16]bool{}
	for _, event := range []struct {
		code  uint16
		value int32
	}{{29, 1}, {16, 1}, {16, 0}, {29, 0}} {
		raw := make([]byte, inputEventSize)
		binary.NativeEndian.PutUint16(raw[16:], evKey)
		binary.NativeEndian.PutUint16(raw[18:], event.code)
		binary.NativeEndian.PutUint32(raw[20:], uint32(event.value))
		keyboard.handle(raw, dropped, kept)
	}
	_ = keyboard.writer.Flush()
	lines := strings.Split(strings.TrimSpace(output.String()), "\n")
	if len(lines) != 4 {
		t.Fatalf("key log lines = %d, want 4: %q", len(lines), output.String())
	}
	var down keyEvent
	if err := json.Unmarshal([]byte(lines[1]), &down); err != nil {
		t.Fatal(err)
	}
	if down.Code != 16 || down.Label != "A" || down.Name != "KEY_Q" || len(down.Mods) != 1 || down.Mods[0] != "ctrl" {
		t.Errorf("Ctrl+A event = %+v in %q", down, output.String())
	}
}

func TestLegacyCharacterSymbolsStayOutOfTheKeyLog(t *testing.T) {
	layout := testLayout(t, "ru", "", "", false)
	label, typing, modifier, ok := layout.key(16)
	if !ok || label != "Й" || !typing || modifier != "" {
		t.Fatalf("Russian KEY_Q = (%q, %t, %q, %t), want (Й, true, empty, true)",
			label, typing, modifier, ok)
	}

	var output bytes.Buffer
	keyboard := &Keyboard{writer: bufio.NewWriter(&output), mods: make(map[string]int), layout: layout}
	dropped := map[uint16]bool{}
	kept := map[uint16]bool{}
	for _, value := range []int32{1, 0} {
		raw := make([]byte, inputEventSize)
		binary.NativeEndian.PutUint16(raw[16:], evKey)
		binary.NativeEndian.PutUint16(raw[18:], 16)
		binary.NativeEndian.PutUint32(raw[20:], uint32(value))
		keyboard.handle(raw, dropped, kept)
	}
	_ = keyboard.writer.Flush()
	if output.Len() != 0 {
		t.Fatalf("typed Cyrillic key was written to the key log: %q", output.String())
	}
}

func TestUnknownSymbolsStayPrintable(t *testing.T) {
	layout := &keyLayout{main: &compiledKeymap{keys: map[uint16][][]uint32{
		16: {{0x1234}},
	}}}
	if _, typing, _, ok := layout.key(16); !ok || !typing {
		t.Fatalf("unknown symbol typing = %t, ok = %t; want true, true", typing, ok)
	}
}
