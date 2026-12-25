package bundle

import (
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"github.com/omacom/reel/internal/platform"
)

// hyprBind is the part of `hyprctl binds -j` the shortcut filter needs.
type hyprBind struct {
	Mouse        bool   `json:"mouse"`
	Release      bool   `json:"release"`
	NonConsuming bool   `json:"non_consuming"`
	Modmask      int    `json:"modmask"`
	Submap       string `json:"submap"`
	Key          string `json:"key"`
	Keycode      int    `json:"keycode"`
	Description  string `json:"description"`
}

type bindCode struct {
	mask int
	code uint16
}

type bindName struct {
	mask int
	name string
}

// shortcutBinds is the set of Hyprland/Omarchy keybindings active for a take.
// The keystroke log keeps only events that belong to one of these shortcuts, so
// the editor never shows an application shortcut as an Omarchy shortcut.
type shortcutBinds struct {
	byCode map[bindCode]bool
	byName map[bindName]bool
}

func parseShortcutBinds(data []byte) (*shortcutBinds, error) {
	return parseShortcutBindsWithFallback(data, nil)
}

// parseShortcutBindsWithFallback reads the JSON binds and, for Lua code binds
// from Hyprland 0.56 and earlier where `binds -j` prints neither key nor
// keycode, fills the key from the human `hyprctl binds` listing's displayKey.
func parseShortcutBindsWithFallback(data, human []byte) (*shortcutBinds, error) {
	var binds []hyprBind
	if err := json.Unmarshal(data, &binds); err != nil {
		return nil, err
	}
	fallbackKeys := parseNormalBindKeys(human)
	if len(fallbackKeys) != len(binds) {
		fallbackKeys = nil
	}
	set := &shortcutBinds{
		byCode: make(map[bindCode]bool),
		byName: make(map[bindName]bool),
	}
	for index, bind := range binds {
		if bind.Mouse || bind.Release || strings.TrimSpace(bind.Submap) != "" {
			continue
		}
		if bind.NonConsuming && bind.Modmask == 0 {
			continue
		}
		if strings.TrimSpace(bind.Description) == "" {
			continue
		}
		raw := shortcutBindKey(bind.Key)
		if raw == "" && bind.Keycode == 0 && index < len(fallbackKeys) {
			raw = shortcutBindKey(fallbackKeys[index])
		}
		if raw == "" && bind.Keycode > 0 {
			raw = "code:" + strconv.Itoa(bind.Keycode)
		}
		if raw == "" {
			continue
		}
		lower := strings.ToLower(raw)
		if strings.HasPrefix(lower, "mouse") || strings.HasPrefix(lower, "switch:") {
			continue
		}
		code := 0
		if strings.HasPrefix(lower, "code:") {
			value, err := strconv.Atoi(raw[len("code:"):])
			if err != nil || value <= 8 || value == 201 {
				// 201 is the Copilot key, which duplicates a real key, as
				// Omarchy's keybindings menu hides it.
				continue
			}
			code = value - 8
		}
		if code > 0 {
			set.byCode[bindCode{mask: bind.Modmask, code: uint16(code)}] = true
			continue
		}
		if strings.HasPrefix(lower, "xf86") || isKeysymName(raw) {
			set.byName[bindName{mask: bind.Modmask, name: lower}] = true
		}
	}
	return set, nil
}

// shortcutBindKey is the final key token of a Hyprland bind key or Lua
// displayKey chord: `SUPER + R` and `SUPER+R` both become `R`, and
// `SUPER + code:20` becomes `code:20`.
func shortcutBindKey(raw string) string {
	value := strings.TrimSpace(raw)
	if index := strings.LastIndex(value, "+"); index >= 0 {
		value = strings.TrimSpace(value[index+1:])
	}
	return value
}

// parseNormalBindKeys reads one key field per bind from `hyprctl binds` human
// output. Its order matches `hyprctl binds -j`, and its key field falls back to
// the Lua displayKey when the JSON key is empty.
func parseNormalBindKeys(data []byte) []string {
	if len(data) == 0 {
		return nil
	}
	var keys []string
	for _, line := range strings.Split(string(data), "\n") {
		trimmed := strings.TrimSpace(line)
		value, ok := strings.CutPrefix(trimmed, "key:")
		if !ok {
			continue
		}
		keys = append(keys, strings.TrimSpace(value))
	}
	return keys
}

func isKeysymName(value string) bool {
	if value == "" {
		return false
	}
	for _, r := range value {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') ||
			r == '_' || r == '-' || r == '+' {
			continue
		}
		return false
	}
	return true
}

func loadShortcutBinds() (*shortcutBinds, error) {
	output, err := platform.RunStdoutWithin(time.Second, "hyprctl", "binds", "-j")
	if err != nil {
		return nil, err
	}
	human, _ := platform.RunStdoutWithin(time.Second, "hyprctl", "binds")
	return parseShortcutBindsWithFallback([]byte(output), []byte(human))
}

func shortcutModifierMask(mods map[string]int) int {
	mask := 0
	if mods["shift"] > 0 {
		mask |= 1
	}
	if mods["ctrl"] > 0 {
		mask |= 4
	}
	if mods["alt"] > 0 {
		mask |= 8
	}
	if mods["meta"] > 0 {
		mask |= 64
	}
	return mask
}

func (s *shortcutBinds) allows(layout *keyLayout, code uint16, mask int) bool {
	if s == nil {
		return true
	}
	if s.byCode[bindCode{mask: mask, code: code}] {
		return true
	}
	if layout == nil {
		return false
	}
	name := layout.shortcutSymbol(code)
	if name == "" || strings.EqualFold(name, "NoSymbol") {
		return false
	}
	return s.byName[bindName{mask: mask, name: strings.ToLower(name)}]
}
