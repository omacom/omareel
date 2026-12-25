package bundle

import (
	"bufio"
	"bytes"
	"os/exec"
	"strings"
	"testing"
)

func TestParseShortcutBindsFiltersAndResolvesKeycodes(t *testing.T) {
	data := []byte(`[
		{"mouse": false, "release": false, "non_consuming": false, "modmask": 64, "submap": "", "key": "R", "keycode": 0, "description": "Reel start/stop"},
		{"mouse": false, "release": false, "non_consuming": false, "modmask": 65, "submap": "", "key": "R", "keycode": 0, "description": "Reel panel"},
		{"mouse": false, "release": false, "non_consuming": false, "modmask": 12, "submap": "", "key": "", "keycode": 21, "description": "Reel zoom in"},
		{"mouse": false, "release": false, "non_consuming": false, "modmask": 12, "submap": "", "key": "code:20", "keycode": 0, "description": "Expand window left"},
		{"mouse": false, "release": true, "non_consuming": false, "modmask": 12, "submap": "", "key": "", "keycode": 113, "description": "Reel pan left release"},
		{"mouse": true, "release": false, "non_consuming": false, "modmask": 64, "submap": "", "key": "mouse:272", "keycode": 0, "description": "Move window"},
		{"mouse": false, "release": false, "non_consuming": false, "modmask": 64, "submap": "resize", "key": "H", "keycode": 0, "description": "Submap bind"},
		{"mouse": false, "release": false, "non_consuming": true, "modmask": 0, "submap": "", "key": "Escape", "keycode": 0, "description": "Superwhisper: cancel"},
		{"mouse": false, "release": false, "non_consuming": true, "modmask": 4, "submap": "", "key": "SPACE", "keycode": 0, "description": "Direct input for the terminal prefix"},
		{"mouse": false, "release": false, "non_consuming": false, "modmask": 0, "submap": "", "key": "XF86AudioRaiseVolume", "keycode": 0, "description": "Volume up"},
		{"mouse": false, "release": false, "non_consuming": false, "modmask": 12, "submap": "", "key": "mouse_up", "keycode": 0, "description": "Reel zoom in"},
		{"mouse": false, "release": false, "non_consuming": false, "modmask": 65, "submap": "", "key": "", "keycode": 201, "description": "Omarchy menu"},
		{"mouse": false, "release": false, "non_consuming": false, "modmask": 64, "submap": "", "key": "R", "keycode": 0, "description": ""},
		{"mouse": false, "release": false, "non_consuming": false, "modmask": 0, "submap": "", "key": "switch:on:Lid Switch", "keycode": 0, "description": "Lid"}
	]`)
	set, err := parseShortcutBinds(data)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []bindName{
		{mask: 64, name: "r"},
		{mask: 65, name: "r"},
		{mask: 4, name: "space"},
		{mask: 0, name: "xf86audioraisevolume"},
	} {
		if !set.byName[want] {
			t.Errorf("missing name bind %+v in %+v", want, set.byName)
		}
	}
	for _, unwanted := range []bindName{
		{mask: 0, name: "escape"},
		{mask: 12, name: "mouse_up"},
		{mask: 64, name: "h"},
		{mask: 0, name: "switch:on:lid switch"},
	} {
		if set.byName[unwanted] {
			t.Errorf("unexpected name bind %+v", unwanted)
		}
	}
	if len(set.byName) != 4 {
		t.Errorf("byName = %+v, want 4 entries", set.byName)
	}
	if !set.byCode[bindCode{mask: 12, code: 21 - 8}] || !set.byCode[bindCode{mask: 12, code: 20 - 8}] {
		t.Errorf("code binds = %+v, want code:21 and code:20", set.byCode)
	}
	if len(set.byCode) != 2 {
		t.Errorf("byCode = %+v, want only the two non-release code binds", set.byCode)
	}
}

func TestLuaCodeBindsReadTheirHumanDisplayChord(t *testing.T) {
	data := []byte(`[
		{"mouse": false, "release": false, "non_consuming": false, "modmask": 64, "submap": "", "key": "", "keycode": 0, "description": "Switch to workspace 1"},
		{"mouse": false, "release": false, "non_consuming": false, "modmask": 12, "submap": "", "key": "", "keycode": 0, "description": "Reel zoom in"},
		{"mouse": false, "release": false, "non_consuming": false, "modmask": 65, "submap": "", "key": "", "keycode": 0, "description": "Compact chord"}
	]`)
	human := []byte("bind\n" +
		"\tmodmask: 64\n" +
		"\tsubmap:\n" +
		"\tkey: SUPER + code:10\n" +
		"\tkeycode: 0\n" +
		"\tdescription: Switch to workspace 1\n\n" +
		"bind\n" +
		"\tmodmask: 12\n" +
		"\tsubmap:\n" +
		"\tkey: CTRL + ALT + code:21\n" +
		"\tkeycode: 0\n" +
		"\tdescription: Reel zoom in\n\n" +
		"bind\n" +
		"\tmodmask: 65\n" +
		"\tsubmap:\n" +
		"\tkey: SUPER+SHIFT+code:12\n" +
		"\tkeycode: 0\n" +
		"\tdescription: Compact chord\n")
	set, err := parseShortcutBindsWithFallback(data, human)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []bindCode{
		{mask: 64, code: 10 - 8},
		{mask: 12, code: 21 - 8},
		{mask: 65, code: 12 - 8},
	} {
		if !set.byCode[want] {
			t.Errorf("missing Lua code bind %+v in %+v", want, set.byCode)
		}
	}
	if len(set.byCode) != 3 || len(set.byName) != 0 {
		t.Errorf("binds = %+v, want only the three physical code binds", set)
	}
}

func TestShortcutBindsMatchActiveLayoutNamesAndPhysicalCodes(t *testing.T) {
	set := &shortcutBinds{
		byCode: map[bindCode]bool{{mask: 12, code: 13}: true},
		byName: map[bindName]bool{
			{mask: 64, name: "r"}:           true,
			{mask: 64, name: "asciicircum"}: true,
		},
	}
	layout := &keyLayout{
		activeGroup: 0,
		main: &compiledKeymap{names: map[uint16][][]string{
			19: {{"r", "R"}},
			13: {{"asciicircum", "asciitilde"}},
		}},
	}
	if !set.allows(layout, 19, 64) || set.allows(layout, 19, 0) {
		t.Error("keysym bind did not match its modifier mask")
	}
	if !set.allows(layout, 13, 12) {
		t.Error("keycode bind did not match its physical code and mask")
	}
	if !set.allows(layout, 13, 64) {
		t.Error("keysym bind on the same physical key did not match")
	}
	if set.allows(layout, 13, 0) {
		t.Error("keycode bind matched a different modifier mask")
	}
	if set.allows(nil, 19, 64) {
		t.Error("keysym bind matched without a keymap")
	}
	if !set.allows(nil, 13, 12) {
		t.Error("physical keycode bind needed a keymap")
	}
}

func TestKeycodeBindsUseTheActiveLayoutLabel(t *testing.T) {
	if _, err := exec.LookPath("xkbcli"); err != nil {
		t.Skip("xkbcli is not installed")
	}
	cases := []struct {
		layout string
		code   uint16
		label  string
	}{
		{"us", 13, "="},
		{"jp", 13, "^"},
		{"de", 41, "^"},
	}
	for _, test := range cases {
		layout := testLayout(t, test.layout, "", "", false)
		label, _, _, ok := layout.key(test.code)
		if !ok || label != test.label {
			t.Errorf("%s key %d label = %q (ok=%t), want %q", test.layout, test.code, label, ok, test.label)
		}
	}
}

func TestKeyboardLogsOnlyOmarchyShortcuts(t *testing.T) {
	set := &shortcutBinds{
		byCode: map[bindCode]bool{{mask: 12, code: 13}: true},
		byName: map[bindName]bool{{mask: 64, name: "r"}: true},
	}
	layout := &keyLayout{
		activeGroup: 0,
		main: &compiledKeymap{names: map[uint16][][]string{
			19: {{"r", "R"}},
			13: {{"equal", "plus"}},
			38: {{"l", "L"}},
		}},
	}
	var output bytes.Buffer
	keyboard := &Keyboard{
		writer: bufio.NewWriter(&output),
		mods:   make(map[string]int),
		layout: layout,
		binds:  set,
	}
	dropped := map[uint16]bool{}
	kept := map[uint16]bool{}
	key := func(code uint16, value int32) {
		keyboard.handle(keyInputBytes(evKey, code, value), dropped, kept)
	}

	// Ctrl+L is an application shortcut, not an Omarchy bind: dropped.
	key(29, 1)
	key(38, 1)
	key(38, 0)
	key(29, 0)

	// Super+R is an Omarchy bind: logged with its modifiers.
	key(125, 1)
	key(19, 1)
	key(19, 0)
	key(125, 0)

	// Ctrl+Alt+code:21 is an Omarchy keycode bind; physical code 13 is equal.
	key(29, 1)
	key(56, 1)
	key(13, 1)
	key(13, 0)
	key(56, 0)
	key(29, 0)

	_ = keyboard.writer.Flush()
	log := output.String()
	if strings.Contains(log, `"code":38`) {
		t.Fatalf("unbound application shortcut was logged: %q", log)
	}
	if !strings.Contains(log, `"code":19,"name":"KEY_R","mods":["meta"]`) {
		t.Fatalf("bound Super+R was not logged with its modifier: %q", log)
	}
	if !strings.Contains(log, `"code":13,"name":"KEY_EQUAL","mods":["ctrl","alt"]`) {
		t.Fatalf("bound Ctrl+Alt+code:21 was not logged: %q", log)
	}
}
