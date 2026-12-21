package bundle

import (
	"fmt"
	"strings"
)

// keyInfo is the US fallback for a scancode's name, typing decision, and
// modifier. The recorder resolves the active layout (layout.go) when Hyprland
// and xkbcli provide it; the US labels here are never written as authoritative
// bundle labels.
type keyInfo struct {
	name      string
	label     string
	printable bool
	modifier  string
}

var keyTable = func() map[uint16]keyInfo {
	table := map[uint16]keyInfo{
		1:   {"KEY_ESC", "Esc", false, ""},
		2:   {"KEY_1", "1", true, ""},
		3:   {"KEY_2", "2", true, ""},
		4:   {"KEY_3", "3", true, ""},
		5:   {"KEY_4", "4", true, ""},
		6:   {"KEY_5", "5", true, ""},
		7:   {"KEY_6", "6", true, ""},
		8:   {"KEY_7", "7", true, ""},
		9:   {"KEY_8", "8", true, ""},
		10:  {"KEY_9", "9", true, ""},
		11:  {"KEY_0", "0", true, ""},
		12:  {"KEY_MINUS", "-", true, ""},
		13:  {"KEY_EQUAL", "=", true, ""},
		14:  {"KEY_BACKSPACE", "Backspace", false, ""},
		15:  {"KEY_TAB", "Tab", false, ""},
		26:  {"KEY_LEFTBRACE", "[", true, ""},
		27:  {"KEY_RIGHTBRACE", "]", true, ""},
		28:  {"KEY_ENTER", "Enter", false, ""},
		29:  {"KEY_LEFTCTRL", "Ctrl", false, "ctrl"},
		39:  {"KEY_SEMICOLON", ";", true, ""},
		40:  {"KEY_APOSTROPHE", "'", true, ""},
		41:  {"KEY_GRAVE", "`", true, ""},
		42:  {"KEY_LEFTSHIFT", "Shift", false, "shift"},
		43:  {"KEY_BACKSLASH", "\\", true, ""},
		51:  {"KEY_COMMA", ",", true, ""},
		52:  {"KEY_DOT", ".", true, ""},
		53:  {"KEY_SLASH", "/", true, ""},
		54:  {"KEY_RIGHTSHIFT", "Shift", false, "shift"},
		55:  {"KEY_KPASTERISK", "Num *", true, ""},
		56:  {"KEY_LEFTALT", "Alt", false, "alt"},
		57:  {"KEY_SPACE", "Space", true, ""},
		58:  {"KEY_CAPSLOCK", "Caps Lock", false, "caps"},
		69:  {"KEY_NUMLOCK", "Num Lock", false, ""},
		70:  {"KEY_SCROLLLOCK", "Scroll Lock", false, ""},
		74:  {"KEY_KPMINUS", "Num -", true, ""},
		78:  {"KEY_KPPLUS", "Num +", true, ""},
		83:  {"KEY_KPDOT", "Num .", true, ""},
		87:  {"KEY_F11", "F11", false, ""},
		88:  {"KEY_F12", "F12", false, ""},
		96:  {"KEY_KPENTER", "Num Enter", false, ""},
		97:  {"KEY_RIGHTCTRL", "Ctrl", false, "ctrl"},
		98:  {"KEY_KPSLASH", "Num /", true, ""},
		99:  {"KEY_SYSRQ", "Print Screen", false, ""},
		100: {"KEY_RIGHTALT", "AltGr", false, "altgr"},
		102: {"KEY_HOME", "Home", false, ""},
		103: {"KEY_UP", "Up", false, ""},
		104: {"KEY_PAGEUP", "Page Up", false, ""},
		105: {"KEY_LEFT", "Left", false, ""},
		106: {"KEY_RIGHT", "Right", false, ""},
		107: {"KEY_END", "End", false, ""},
		108: {"KEY_DOWN", "Down", false, ""},
		109: {"KEY_PAGEDOWN", "Page Down", false, ""},
		110: {"KEY_INSERT", "Insert", false, ""},
		111: {"KEY_DELETE", "Delete", false, ""},
		113: {"KEY_MUTE", "Mute", false, ""},
		114: {"KEY_VOLUMEDOWN", "Volume Down", false, ""},
		115: {"KEY_VOLUMEUP", "Volume Up", false, ""},
		116: {"KEY_POWER", "Power", false, ""},
		117: {"KEY_KPEQUAL", "Num =", true, ""},
		119: {"KEY_PAUSE", "Pause", false, ""},
		121: {"KEY_KPCOMMA", "Num ,", true, ""},
		125: {"KEY_LEFTMETA", "Super", false, "meta"},
		126: {"KEY_RIGHTMETA", "Super", false, "meta"},
		127: {"KEY_COMPOSE", "Menu", false, ""},
	}
	letters := "QWERTYUIOPASDFGHJKLZXCVBNM"
	// Linux maps KEY_Q..KEY_P then KEY_A..KEY_L then KEY_Z..KEY_M.
	codes := []uint16{
		16, 17, 18, 19, 20, 21, 22, 23, 24, 25,
		30, 31, 32, 33, 34, 35, 36, 37, 38,
		44, 45, 46, 47, 48, 49, 50,
	}
	for index, code := range codes {
		label := string(letters[index])
		table[code] = keyInfo{
			name:      "KEY_" + label,
			label:     label,
			printable: true,
		}
	}
	for code := uint16(59); code <= 68; code++ {
		number := code - 58
		table[code] = keyInfo{
			name:  fmt.Sprintf("KEY_F%d", number),
			label: fmt.Sprintf("F%d", number),
		}
	}
	for code := uint16(71); code <= 82; code++ {
		number := code - 71
		table[code] = keyInfo{
			name:      fmt.Sprintf("KEY_KP%d", number),
			label:     fmt.Sprintf("Num %d", number),
			printable: true,
		}
	}
	return table
}()

// keyFor reports the fallback name, display label, and whether a key types
// text. An unresolved key is treated as typing text: when the active layout
// could not compile, codes outside the US table may still produce characters,
// and they must be filtered without a shortcut modifier. Unknown keys keep a
// readable KEY_<code> name and no label.
func keyFor(code uint16) keyInfo {
	if info, ok := keyTable[code]; ok {
		return info
	}
	return keyInfo{name: fmt.Sprintf("KEY_%d", code), printable: true}
}

// isModifier reports the modifier a scancode represents, if any.
func isModifier(info keyInfo) string {
	return strings.ToLower(info.modifier)
}
