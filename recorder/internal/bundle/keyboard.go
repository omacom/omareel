package bundle

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unsafe"

	"github.com/omacom/reel/internal/platform"
	"golang.org/x/sys/unix"
)

// Keyboard records shortcut keys while a bundle take runs. It is deliberately
// separate from the pointer telemetry: the pointer listener owns its devices,
// and evdev allows a second reader.
//
// Only shortcuts are written. A key that types text without Ctrl, Alt, or
// Super held is dropped, and its release with it, so passwords typed while
// recording never reach the bundle.
type Keyboard struct {
	output  *os.File
	writer  *bufio.Writer
	devices []*os.File
	stop    chan struct{}
	done    sync.WaitGroup
	writeMu sync.Mutex

	modsMu sync.Mutex
	mods   map[uint16]int

	// evdev timestamps are CLOCK_REALTIME on this kernel; the bundle stores
	// CLOCK_MONOTONIC microseconds. These are sampled together at the start so
	// each key event lands on the same clock as the pointer telemetry.
	clockRealUS int64
	clockMonoUS int64
}

// StartKeyboard opens every keyboard node and begins recording shortcuts.
// A machine with no readable keyboard keeps recording without key data.
func StartKeyboard(paths platform.Paths, t0ns uint64) *Keyboard {
	realUS := time.Now().UnixMicro()
	monoUS := monotonicMicros()
	if monoUS == 0 && t0ns > 0 {
		monoUS = int64(t0ns / 1_000)
	}
	output, err := os.OpenFile(paths.SessionKeys, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		platform.Log(paths, "keys: cannot open "+paths.SessionKeys+": "+err.Error())
		return nil
	}
	devices, err := openKeyboards()
	if err != nil || len(devices) == 0 {
		if err != nil {
			platform.Log(paths, "keys: "+err.Error())
		} else {
			platform.Log(paths, "keys: no keyboard device is readable")
		}
		_ = output.Close()
		return nil
	}
	names := make([]string, 0, len(devices))
	for _, device := range devices {
		names = append(names, device.Name())
	}
	platform.Log(paths, "keys: watching "+strings.Join(names, ", "))
	keyboard := &Keyboard{
		output:      output,
		writer:      bufio.NewWriter(output),
		devices:     devices,
		stop:        make(chan struct{}),
		mods:        make(map[uint16]int),
		clockRealUS: realUS,
		clockMonoUS: monoUS,
	}
	for _, device := range devices {
		keyboard.done.Add(1)
		go keyboard.read(device)
	}
	return keyboard
}

// keyEvent is one line in the keyboard log.
type keyEvent struct {
	Type  string   `json:"type"`
	TUS   int64    `json:"t_us"`
	State string   `json:"state"`
	Code  int      `json:"code"`
	Name  string   `json:"name,omitempty"`
	Label string   `json:"label,omitempty"`
	Mods  []string `json:"mods,omitempty"`
}

// Close stops every reader and flushes the log. The readers poll with a
// timeout instead of blocking in a read: closing an evdev descriptor from
// another goroutine does not wake a blocked read on Linux, and waiting for
// one left the recorder process alive after a stop.
func (k *Keyboard) Close() {
	if k == nil {
		return
	}
	close(k.stop)
	k.done.Wait()
	for _, device := range k.devices {
		_ = device.Close()
	}
	k.writeMu.Lock()
	_ = k.writer.Flush()
	k.writeMu.Unlock()
	_ = k.output.Close()
}

func (k *Keyboard) read(device *os.File) {
	defer k.done.Done()
	buffer := make([]byte, inputEventSize*64)
	dropped := make(map[uint16]bool)
	kept := make(map[uint16]bool)
	fds := []unix.PollFd{{Fd: int32(device.Fd()), Events: unix.POLLIN}}
	for {
		select {
		case <-k.stop:
			return
		default:
		}
		if _, err := unix.Poll(fds, 100); err != nil {
			if errors.Is(err, unix.EINTR) {
				continue
			}
			return
		}
		if fds[0].Revents&(unix.POLLERR|unix.POLLHUP|unix.POLLNVAL) != 0 {
			return
		}
		if fds[0].Revents&unix.POLLIN == 0 {
			continue
		}
		count, err := unix.Read(int(device.Fd()), buffer)
		if err != nil {
			if errors.Is(err, unix.EINTR) || errors.Is(err, unix.EAGAIN) {
				continue
			}
			return
		}
		for offset := 0; offset+inputEventSize <= count; offset += inputEventSize {
			k.handle(buffer[offset:offset+inputEventSize], dropped, kept)
		}
	}
}

func (k *Keyboard) handle(raw []byte, dropped, kept map[uint16]bool) {
	eventType := binary.NativeEndian.Uint16(raw[16:])
	code := binary.NativeEndian.Uint16(raw[18:])
	value := int32(binary.NativeEndian.Uint32(raw[20:]))
	if eventType != evKey || value == 2 {
		return
	}
	micros := k.eventTimeMicros(raw)
	info := keyFor(code)
	modifier := info.modifier

	switch value {
	case 1:
		if modifier == "shift" || modifier == "altgr" || modifier == "caps" {
			k.addMod(code)
			dropped[code] = true
			return
		}
		if modifier == "ctrl" || modifier == "alt" || modifier == "meta" {
			k.write(down(k, micros, code, info))
			k.addMod(code)
			kept[code] = true
			return
		}
		if info.printable && !k.shortcutHeld() {
			dropped[code] = true
			return
		}
		k.write(down(k, micros, code, info))
		kept[code] = true
	case 0:
		if modifier == "shift" || modifier == "altgr" || modifier == "caps" || modifier == "ctrl" || modifier == "alt" || modifier == "meta" {
			k.removeMod(code)
		}
		if dropped[code] {
			delete(dropped, code)
			return
		}
		if kept[code] {
			k.write(keyEvent{TUS: micros, State: "up", Code: int(code)})
			delete(kept, code)
		}
	}
}

func down(k *Keyboard, micros int64, code uint16, info keyInfo) keyEvent {
	event := keyEvent{
		TUS:   micros,
		Type:  "key",
		State: "down",
		Code:  int(code),
		Name:  info.name,
		Label: info.label,
		Mods:  k.modifierNames(),
	}
	return event
}

func (k *Keyboard) write(event keyEvent) {
	body, err := json.Marshal(event)
	if err != nil {
		return
	}
	k.writeMu.Lock()
	defer k.writeMu.Unlock()
	if _, err := k.writer.Write(append(body, '\n')); err != nil {
		return
	}
	_ = k.writer.Flush()
}

func (k *Keyboard) addMod(code uint16) {
	k.modsMu.Lock()
	k.mods[code]++
	k.modsMu.Unlock()
}

func (k *Keyboard) removeMod(code uint16) {
	k.modsMu.Lock()
	if k.mods[code] > 1 {
		k.mods[code]--
	} else {
		delete(k.mods, code)
	}
	k.modsMu.Unlock()
}

func (k *Keyboard) shortcutHeld() bool {
	k.modsMu.Lock()
	defer k.modsMu.Unlock()
	for code, count := range k.mods {
		if count == 0 {
			continue
		}
		switch code {
		case 29, 97, 56, 125, 126: // Ctrl, Alt, Meta
			return true
		}
	}
	return false
}

func (k *Keyboard) modifierNames() []string {
	k.modsMu.Lock()
	defer k.modsMu.Unlock()
	held := func(codes ...uint16) bool {
		for _, code := range codes {
			if k.mods[code] > 0 {
				return true
			}
		}
		return false
	}
	names := make([]string, 0, 4)
	if held(29, 97) {
		names = append(names, "ctrl")
	}
	if held(42, 54) {
		names = append(names, "shift")
	}
	if held(56) {
		names = append(names, "alt")
	}
	if held(125, 126) {
		names = append(names, "meta")
	}
	return names
}

func eventMicros(raw []byte) int64 {
	seconds := int64(binary.NativeEndian.Uint64(raw[0:]))
	micros := int64(binary.NativeEndian.Uint64(raw[8:]))
	return seconds*1_000_000 + micros
}

// monotonicMicros is CLOCK_MONOTONIC in microseconds, the bundle's clock.
// It returns 0 when the clock cannot be read; the caller falls back to the
// take's start stamp.
func monotonicMicros() int64 {
	var ts unix.Timespec
	if err := unix.ClockGettime(unix.CLOCK_MONOTONIC, &ts); err != nil {
		return 0
	}
	return ts.Sec*1_000_000 + ts.Nsec/1_000
}

// eventTimeMicros puts an evdev event on the bundle's CLOCK_MONOTONIC clock.
// evdev stamps input_event with CLOCK_REALTIME on this kernel; other builds
// use CLOCK_MONOTONIC. The two clocks are decades apart, so the closer one is
// unambiguous.
func (k *Keyboard) eventTimeMicros(raw []byte) int64 {
	event := eventMicros(raw)
	realDelta := event - k.clockRealUS
	if realDelta < 0 {
		realDelta = -realDelta
	}
	monoDelta := event - k.clockMonoUS
	if monoDelta < 0 {
		monoDelta = -monoDelta
	}
	if realDelta < monoDelta {
		return event - (k.clockRealUS - k.clockMonoUS)
	}
	return event
}

const (
	evKey          = 0x01
	evRel          = 0x02
	evAbs          = 0x03
	relX           = 0x00
	absX           = 0x00
	inputEventSize = 24
	keyA           = 30
	keyEsc         = 1
)

// openKeyboards returns the event nodes that look like keyboards. A pointer is
// excluded even when it reports a few extra keys.
func openKeyboards() ([]*os.File, error) {
	entries, err := os.ReadDir("/dev/input")
	if err != nil {
		return nil, err
	}
	var devices []*os.File
	for _, entry := range entries {
		name := entry.Name()
		if len(name) <= 5 || name[:5] != "event" {
			continue
		}
		path := filepath.Join("/dev/input", name)
		file, err := os.Open(path)
		if err != nil {
			continue
		}
		if !isKeyboard(file) {
			_ = file.Close()
			continue
		}
		devices = append(devices, file)
	}
	return devices, nil
}

func isKeyboard(file *os.File) bool {
	types := capabilityBits(file, 0)
	if !hasCapability(types, evKey) {
		return false
	}
	keys := capabilityBits(file, evKey)
	if !hasCapability(keys, keyA) && !hasCapability(keys, keyEsc) {
		return false
	}
	if hasCapability(types, evRel) && hasCapability(capabilityBits(file, evRel), relX) {
		return false
	}
	if hasCapability(types, evAbs) && hasCapability(capabilityBits(file, evAbs), absX) {
		return false
	}
	return true
}

func capabilityBits(file *os.File, ev uint32) [8]uint64 {
	var bits [8]uint64
	length := uint64(unsafe.Sizeof(bits))
	request := (uint64(2) << 30) | (length << 16) | (uint64('E') << 8) | (0x20 + uint64(ev))
	_, _, errno := unix.Syscall(
		unix.SYS_IOCTL,
		file.Fd(),
		uintptr(request),
		uintptr(unsafe.Pointer(&bits[0])),
	)
	if errno != 0 {
		return [8]uint64{}
	}
	return bits
}

func hasCapability(bits [8]uint64, code uint16) bool {
	word := int(code) / 64
	bit := uint(code) % 64
	if word < 0 || word >= len(bits) {
		return false
	}
	return bits[word]&(1<<bit) != 0
}
