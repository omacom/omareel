package bundle

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/omacom/reel/internal/platform"
)

// KeyboardNames is one keyboard's XKB configuration from `hyprctl devices -j`,
// plus which of its layouts is active and which locks are on.
type KeyboardNames struct {
	Name         string
	Rules        string
	Model        string
	Layout       string
	Variant      string
	Options      string
	ActiveLayout *int
	ActiveKeymap string
	CapsLock     bool
	NumLock      bool
}

func (k KeyboardNames) sameKeymap(other KeyboardNames) bool {
	return k.Rules == other.Rules && k.Model == other.Model &&
		k.Layout == other.Layout && k.Variant == other.Variant &&
		k.Options == other.Options
}

// Keyboards is Hyprland's main keyboard and the other distinct keymaps its
// keyboards use, which the typing and modifier decisions also consult.
type Keyboards struct {
	Main   KeyboardNames
	Others []KeyboardNames
}

type hyprKeyboard struct {
	Name         string `json:"name"`
	Rules        string `json:"rules"`
	Model        string `json:"model"`
	Layout       string `json:"layout"`
	Variant      string `json:"variant"`
	Options      string `json:"options"`
	ActiveLayout *int   `json:"active_layout_index"`
	ActiveKeymap string `json:"active_keymap"`
	CapsLock     bool   `json:"capsLock"`
	NumLock      bool   `json:"numLock"`
	Main         bool   `json:"main"`
}

// keyboardsFromDevices reads the keyboards in `hyprctl devices -j`'s answer:
// the one marked main (else the first) and one representative of every other
// distinct keymap. ok is false when there are no keyboards.
func keyboardsFromDevices(data []byte) (Keyboards, bool) {
	var devices struct {
		Keyboards []hyprKeyboard `json:"keyboards"`
	}
	if err := json.Unmarshal(data, &devices); err != nil || len(devices.Keyboards) == 0 {
		return Keyboards{}, false
	}
	all := make([]KeyboardNames, 0, len(devices.Keyboards))
	mainIndex := -1
	for index, keyboard := range devices.Keyboards {
		names := KeyboardNames{
			Name:         keyboard.Name,
			Rules:        keyboard.Rules,
			Model:        keyboard.Model,
			Layout:       keyboard.Layout,
			Variant:      keyboard.Variant,
			Options:      keyboard.Options,
			ActiveKeymap: keyboard.ActiveKeymap,
			CapsLock:     keyboard.CapsLock,
			NumLock:      keyboard.NumLock,
		}
		if keyboard.ActiveLayout != nil && *keyboard.ActiveLayout >= 0 {
			active := *keyboard.ActiveLayout
			names.ActiveLayout = &active
		}
		if keyboard.Main && mainIndex < 0 {
			mainIndex = index
		}
		all = append(all, names)
	}
	if mainIndex < 0 {
		mainIndex = 0
	}
	main := all[mainIndex]
	var others []KeyboardNames
	for _, names := range all {
		if main.sameKeymap(names) {
			continue
		}
		duplicate := false
		for _, existing := range others {
			if existing.sameKeymap(names) {
				duplicate = true
				break
			}
		}
		if !duplicate {
			others = append(others, names)
		}
	}
	return Keyboards{Main: main, Others: others}, true
}

// activeLayoutEvent parses a Hyprland `activelayout>>KEYBOARD,LAYOUT` event.
func activeLayoutEvent(line string) (keyboard, layout string, ok bool) {
	body, found := strings.CutPrefix(line, "activelayout>>")
	if !found {
		return "", "", false
	}
	keyboard, layout, found = strings.Cut(body, ",")
	if !found {
		return "", "", false
	}
	return keyboard, layout, true
}

// compiledKeymap is the part of an XKB keymap the recorder needs: every key's
// keysyms by group and level, its symbol names for matching Hyprland binds by
// keysym, and its layout descriptions.
type compiledKeymap struct {
	keys       map[uint16][][]uint32
	names      map[uint16][][]string
	groupNames []string
}

// keyLayout is the keyboards' compiled keymaps plus the main keyboard's active
// layout and Num Lock state.
type keyLayout struct {
	mu           sync.RWMutex
	mainName     string
	main         *compiledKeymap
	others       []*compiledKeymap
	activeGroup  int
	numLock      bool
	resolveBySym bool
}

// parseResolveBindsBySym reads `hyprctl -j getoption
// input:resolve_binds_by_sym`. Hyprland's default resolves key names through
// its static translation keymap; when true it resolves through the event
// keyboard's active layout instead.
func parseResolveBindsBySym(data []byte) bool {
	var option struct {
		Bool bool `json:"bool"`
	}
	return json.Unmarshal(data, &option) == nil && option.Bool
}

func resolveBindsBySym() bool {
	output, err := platform.RunStdoutWithin(time.Second,
		"hyprctl", "-j", "getoption", "input:resolve_binds_by_sym")
	return err == nil && parseResolveBindsBySym([]byte(output))
}

// hyprlandKeyLayout reads Hyprland's keyboards and compiles their keymaps. It
// fails and leaves the recorder with US names when Hyprland does not list its
// keyboards or a keymap cannot compile.
func hyprlandKeyLayout() (*keyLayout, error) {
	output, err := platform.RunStdoutWithin(time.Second, "hyprctl", "devices", "-j")
	if err == nil {
		if keyboards, ok := keyboardsFromDevices([]byte(output)); ok {
			layout, compileErr := newKeyLayout(keyboards)
			if compileErr == nil {
				layout.resolveBySym = resolveBindsBySym()
				return layout, nil
			}
			return nil, fmt.Errorf(
				"could not compile keyboard layouts (main %q, variant %q, options %q, %d more): %v; recording keys by their US names",
				keyboards.Main.Layout, keyboards.Main.Variant, keyboards.Main.Options, len(keyboards.Others), compileErr,
			)
		}
	}
	return nil, fmt.Errorf("Hyprland did not list its keyboards; recording keys by their US names")
}

var (
	keycodesLine = regexp.MustCompile(`^\s*<([^>]+)>\s*=\s*(\d+);`)
	keyEntry     = regexp.MustCompile(`(?s)key\s+<([^>]+)>\s*\{(.*?)\};`)
	symbolGroup  = regexp.MustCompile(`symbols\[(\d+)\]\s*=\s*\[([^\]]*)\]`)
	plainArray   = regexp.MustCompile(`\[([^\]]*)\]`)
	groupName    = regexp.MustCompile(`name\[(\d+)\]\s*=\s*"([^"]*)"`)
)

func xkbSection(text, header string) string {
	lines := strings.Split(text, "\n")
	var body strings.Builder
	inside := false
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if !inside {
			if strings.HasPrefix(trimmed, header+" ") && strings.HasSuffix(trimmed, "{") {
				inside = true
			}
			continue
		}
		if strings.TrimSuffix(line, "\r") == "};" {
			break
		}
		body.WriteString(line)
		body.WriteByte('\n')
	}
	return body.String()
}

func parseKeysyms(raw string) []uint32 {
	var syms []uint32
	for _, token := range strings.Split(raw, ",") {
		token = strings.TrimSpace(token)
		if token == "" || token == "NoSymbol" {
			syms = append(syms, 0)
			continue
		}
		value, err := strconv.ParseUint(token, 0, 32)
		if err != nil {
			syms = append(syms, 0)
			continue
		}
		syms = append(syms, uint32(value))
	}
	return syms
}

// parseCompiledKeymap reads `xkbcli compile-keymap`'s text keymap.
func parseKeycodes(text string) map[string]int {
	keycodes := make(map[string]int)
	for _, match := range strings.Split(xkbSection(text, "xkb_keycodes"), "\n") {
		if fields := keycodesLine.FindStringSubmatch(match); fields != nil {
			code, err := strconv.Atoi(fields[2])
			if err == nil {
				keycodes[fields[1]] = code
			}
		}
	}
	return keycodes
}

func parseCompiledKeymap(text string) (*compiledKeymap, error) {
	keycodes := parseKeycodes(text)
	symbols := xkbSection(text, "xkb_symbols")
	if len(keycodes) == 0 || symbols == "" {
		return nil, fmt.Errorf("xkbcli returned no keymap")
	}
	keymap := &compiledKeymap{keys: make(map[uint16][][]uint32)}
	for _, match := range groupName.FindAllStringSubmatch(symbols, -1) {
		index, err := strconv.Atoi(match[1])
		if err != nil || index <= 0 {
			continue
		}
		for len(keymap.groupNames) < index {
			keymap.groupNames = append(keymap.groupNames, "")
		}
		keymap.groupNames[index-1] = match[2]
	}
	for _, match := range keyEntry.FindAllStringSubmatch(symbols, -1) {
		code, ok := keycodes[match[1]]
		if !ok || code <= 8 {
			continue
		}
		var groups [][]uint32
		if strings.Contains(match[2], "symbols[") {
			for _, group := range symbolGroup.FindAllStringSubmatch(match[2], -1) {
				index, err := strconv.Atoi(group[1])
				if err != nil || index <= 0 {
					continue
				}
				for len(groups) < index {
					groups = append(groups, nil)
				}
				groups[index-1] = parseKeysyms(group[2])
			}
		} else {
			for _, array := range plainArray.FindAllStringSubmatch(match[2], -1) {
				groups = append(groups, parseKeysyms(array[1]))
			}
		}
		keymap.keys[uint16(code-8)] = groups
	}
	return keymap, nil
}

// parseCompiledKeymapNames reads the keysym names from xkbcli's pretty output,
// so Hyprland binds written as key names can be matched against the active
// keyboard layout.
func parseCompiledKeymapNames(text string) map[uint16][][]string {
	keycodes := parseKeycodes(text)
	symbols := xkbSection(text, "xkb_symbols")
	if len(keycodes) == 0 || symbols == "" {
		return nil
	}
	names := make(map[uint16][][]string)
	for _, match := range keyEntry.FindAllStringSubmatch(symbols, -1) {
		code, ok := keycodes[match[1]]
		if !ok || code <= 8 {
			continue
		}
		var groups [][]string
		parse := func(raw string) []string {
			tokens := strings.Split(raw, ",")
			out := make([]string, len(tokens))
			for index, token := range tokens {
				out[index] = strings.TrimSpace(token)
			}
			return out
		}
		if strings.Contains(match[2], "symbols[") {
			for _, group := range symbolGroup.FindAllStringSubmatch(match[2], -1) {
				index, err := strconv.Atoi(group[1])
				if err != nil || index <= 0 {
					continue
				}
				for len(groups) < index {
					groups = append(groups, nil)
				}
				groups[index-1] = parse(group[2])
			}
		} else {
			for _, array := range plainArray.FindAllStringSubmatch(match[2], -1) {
				groups = append(groups, parse(array[1]))
			}
		}
		names[uint16(code-8)] = groups
	}
	return names
}

func compileKeymap(names KeyboardNames) (*compiledKeymap, error) {
	output, err := platform.RunStdoutWithin(2*time.Second, "xkbcli", "compile-keymap", "--no-pretty",
		"--rules", names.Rules,
		"--model", names.Model,
		"--layout", names.Layout,
		"--variant", names.Variant,
		"--options", names.Options,
	)
	if err != nil {
		return nil, err
	}
	keymap, err := parseCompiledKeymap(output)
	if err != nil {
		return nil, err
	}
	pretty, err := platform.RunStdoutWithin(2*time.Second, "xkbcli", "compile-keymap",
		"--rules", names.Rules,
		"--model", names.Model,
		"--layout", names.Layout,
		"--variant", names.Variant,
		"--options", names.Options,
	)
	if err != nil {
		return nil, err
	}
	keymap.names = parseCompiledKeymapNames(pretty)
	return keymap, nil
}

func (k *compiledKeymap) groupNamed(name string) int {
	if name == "" {
		return -1
	}
	for index, candidate := range k.groupNames {
		if candidate == name {
			return index
		}
	}
	return -1
}

func newKeyLayout(keyboards Keyboards) (*keyLayout, error) {
	main, err := compileKeymap(keyboards.Main)
	if err != nil {
		return nil, err
	}
	others := make([]*compiledKeymap, 0, len(keyboards.Others))
	for _, names := range keyboards.Others {
		keymap, err := compileKeymap(names)
		if err != nil {
			return nil, err
		}
		others = append(others, keymap)
	}
	active := 0
	if keyboards.Main.ActiveLayout != nil && *keyboards.Main.ActiveLayout >= 0 {
		active = *keyboards.Main.ActiveLayout
	} else if index := main.groupNamed(keyboards.Main.ActiveKeymap); index >= 0 {
		active = index
	}
	if active >= len(main.groupNames) {
		active = 0
	}
	return &keyLayout{
		mainName:    keyboards.Main.Name,
		main:        main,
		others:      others,
		activeGroup: active,
		numLock:     keyboards.Main.NumLock,
	}, nil
}

// followKeyboardLayout applies a compositor layout switch to the main keyboard
// used for labels. Other keyboards' switches do not change the labels.
func (l *keyLayout) followKeyboardLayout(keyboard, name string) bool {
	if l == nil {
		return false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.mainName == "" || l.mainName != keyboard {
		return false
	}
	index := l.main.groupNamed(name)
	if index < 0 {
		return false
	}
	l.activeGroup = index
	return true
}

func keyGroups(keymap *compiledKeymap, code uint16) [][]uint32 {
	if keymap == nil {
		return nil
	}
	return keymap.keys[code]
}

// key reports the active layout's label, whether the key is typing in any
// layout of any keyboard, and the modifier it is in every layout, if they agree.
// ok is false when none of the keymaps has the key.
func (l *keyLayout) key(code uint16) (label string, typing bool, modifier string, ok bool) {
	l.mu.RLock()
	defer l.mu.RUnlock()
	active := l.activeGroup
	numLock := l.numLock

	mainGroups := keyGroups(l.main, code)
	if len(mainGroups) > 0 {
		group := active
		if group >= len(mainGroups) || len(mainGroups[group]) == 0 {
			group = 0
			for index, symbols := range mainGroups {
				if len(symbols) > 0 {
					group = index
					break
				}
			}
		}
		if len(mainGroups[group]) > 0 {
			base := mainGroups[group][0]
			if isKeypadKeysym(base) && numLock && len(mainGroups[group]) > 1 {
				base = mainGroups[group][1]
			}
			label = keysymLabel(base)
		}
		ok = true
	}
	firstModifier := ""
	haveModifier := false
	agreed := true
	for _, keymap := range append([]*compiledKeymap{l.main}, l.others...) {
		groups := keyGroups(keymap, code)
		for _, symbols := range groups {
			if len(symbols) == 0 {
				continue
			}
			ok = true
			for _, symbol := range symbols {
				if keysymIsTyping(symbol) {
					typing = true
				}
			}
			this := keysymModifier(symbols[0])
			if !haveModifier {
				firstModifier = this
				haveModifier = true
			} else if firstModifier != this {
				agreed = false
			}
		}
	}
	if haveModifier && agreed {
		modifier = firstModifier
	}
	return label, typing, modifier, ok
}

// shortcutSymbol returns the single keysym name Hyprland resolves for a
// physical key when matching a bind written by key name. By default Hyprland
// uses its static translation keymap (the first layout group, level 0), even
// while another group is active. With input:resolve_binds_by_sym it uses the
// event keyboard's active group, level 0 instead of every level on the main
// keyboard.
func (l *keyLayout) shortcutSymbol(code uint16) string {
	l.mu.RLock()
	defer l.mu.RUnlock()
	if l.main == nil || l.main.names == nil {
		return ""
	}
	groups := l.main.names[code]
	if len(groups) == 0 {
		return ""
	}
	group := 0
	if l.resolveBySym {
		group = l.activeGroup
	}
	if group < 0 || group >= len(groups) || len(groups[group]) == 0 {
		return ""
	}
	return groups[group][0]
}

func isKeypadKeysym(keysym uint32) bool {
	return keysym >= 0xff80 && keysym <= 0xffbd
}

func keysymModifier(keysym uint32) string {
	switch keysym {
	case 0xffe3, 0xffe4:
		return "ctrl"
	case 0xffe1, 0xffe2:
		return "shift"
	case 0xffe7, 0xffe8, 0xffe9, 0xffea:
		return "alt"
	case 0xffeb, 0xffec, 0xffed, 0xffee:
		return "meta"
	}
	return ""
}

func keysymIsTyping(keysym uint32) bool {
	if (keysym >= 0xfe50 && keysym <= 0xfe93) || (keysym >= 0xfe01 && keysym <= 0xfe13) {
		return true
	}
	switch keysym {
	case 0xff20, 0xff7e, 0xff7f, 0xffe1, 0xffe2, 0xffe5, 0xffe6:
		return true
	}
	if c, ok := keysymChar(keysym); ok && !unicode.IsControl(c) {
		return true
	}
	// Keep an unrecognized character symbol from clearing the US fallback's
	// printable flag. Only explicit control, function, mode, and vendor key
	// ranges are known not to type text.
	if keysym == 0 || keysym <= 0x1f || keysym >= 0xfd00 {
		return false
	}
	return true
}

func keysymChar(keysym uint32) (rune, bool) {
	if (keysym >= 0x20 && keysym <= 0x7e) || (keysym >= 0xa0 && keysym <= 0xff) {
		return rune(keysym), true
	}
	if keysym >= 0x01000000 && keysym <= 0x0110ffff {
		value := rune(keysym - 0x01000000)
		if utf8.ValidRune(value) && value >= 0x20 && value <= 0x10ffff {
			return value, true
		}
	}
	if c, ok := legacyKeysymChars[keysym]; ok {
		return c, true
	}
	switch {
	case keysym >= 0xffb0 && keysym <= 0xffb9:
		return rune('0' + keysym - 0xffb0), true
	case keysym == 0xff80:
		return ' ', true
	case keysym == 0xffaa:
		return '*', true
	case keysym == 0xffab:
		return '+', true
	case keysym == 0xffad:
		return '-', true
	case keysym == 0xffae:
		return '.', true
	case keysym == 0xffaf:
		return '/', true
	case keysym == 0xffbd:
		return '=', true
	}
	return 0, false
}

var keysymLabels = map[uint32]string{
	0xff08:     "Backspace",
	0xff09:     "Tab",
	0xff0d:     "Enter",
	0xff14:     "Scroll Lock",
	0xff1b:     "Esc",
	0xff20:     "Compose",
	0xff50:     "Home",
	0xff51:     "Left",
	0xff52:     "Up",
	0xff53:     "Right",
	0xff54:     "Down",
	0xff55:     "Page Up",
	0xff56:     "Page Down",
	0xff57:     "End",
	0xff63:     "Insert",
	0xff7f:     "Num Lock",
	0xff80:     "Space",
	0xff8d:     "Enter",
	0xff95:     "Home",
	0xff96:     "Left",
	0xff97:     "Up",
	0xff98:     "Right",
	0xff99:     "Down",
	0xff9a:     "Page Up",
	0xff9b:     "Page Down",
	0xff9c:     "End",
	0xff9e:     "Insert",
	0xff9f:     "Delete",
	0xffe5:     "Caps Lock",
	0xfe20:     "Tab",
	0xff34:     "Hangul Hanja",
	0xfe5c:     "dead ogonek",
	0x1008ff02: "Brightness Up",
	0x1008ff03: "Brightness Down",
	0x1008ff11: "Volume Down",
	0x1008ff12: "Mute",
	0x1008ff13: "Volume Up",
	0x1008ff14: "Play",
	0x1008ff15: "Stop",
	0x1008ff16: "Previous",
	0x1008ff17: "Next",
	0x1008ff1d: "Calculator",
	0x1008ff26: "Back",
	0x1008ff27: "Forward",
	0x1008ff28: "Stop",
	0x1008ff31: "Pause",
	0x1008ffb2: "Mic Mute",
	0xffff:     "Delete",
}

func upperLabelRune(r rune) string {
	text := string(r)
	upper := strings.ToUpper(text)
	if utf8.RuneCountInString(upper) == 1 {
		return upper
	}
	return text
}

func keysymLabel(keysym uint32) string {
	if keysym == 0 {
		return ""
	}
	if modifier := keysymModifier(keysym); modifier != "" {
		switch modifier {
		case "ctrl":
			return "Ctrl"
		case "shift":
			return "Shift"
		case "alt":
			return "Alt"
		case "meta":
			return "Super"
		}
	}
	switch keysym {
	case 0xfe03:
		return "AltGr"
	case 0xfe50:
		return "`"
	case 0xfe51:
		return "´"
	case 0xfe52:
		return "^"
	case 0xfe53:
		return "~"
	case 0xfe57:
		return "¨"
	case 0xfe58:
		return "°"
	case 0xfe5a:
		return "ˇ"
	case 0xfe5b:
		return "¸"
	}
	keypad := isKeypadKeysym(keysym)
	prefix := ""
	if keypad {
		prefix = "Num "
	}
	if c, ok := keysymChar(keysym); ok && !unicode.IsControl(c) {
		if c == ' ' {
			return prefix + "Space"
		}
		return prefix + upperLabelRune(c)
	}
	if keysym >= 0xffbe && keysym <= 0xffe0 {
		return prefix + fmt.Sprintf("F%d", keysym-0xffbe+1)
	}
	if label, ok := keysymLabels[keysym]; ok {
		return prefix + label
	}
	return ""
}

// layoutSocketPath is Hyprland's event socket for layout switches.
func layoutSocketPath() (string, bool) {
	runtimeDir := os.Getenv("XDG_RUNTIME_DIR")
	signature := os.Getenv("HYPRLAND_INSTANCE_SIGNATURE")
	if runtimeDir == "" || signature == "" {
		return "", false
	}
	return filepath.Join(runtimeDir, "hypr", signature, ".socket2.sock"), true
}
