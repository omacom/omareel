package bundle

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"sort"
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
	mods   map[string]int

	layout     *keyLayout
	layoutConn net.Conn
	binds      *shortcutBinds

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
	layout, layoutErr := hyprlandKeyLayout()
	if layoutErr != nil {
		platform.Log(paths, "keys: "+layoutErr.Error())
	}
	binds, bindErr := loadShortcutBinds()
	if bindErr != nil {
		platform.Log(paths, "keys: "+bindErr.Error()+"; no shortcuts will be shown")
		binds = &shortcutBinds{}
	}
	keyboard := &Keyboard{
		output:      output,
		writer:      bufio.NewWriter(output),
		devices:     devices,
		stop:        make(chan struct{}),
		mods:        make(map[string]int),
		layout:      layout,
		binds:       binds,
		clockRealUS: realUS,
		clockMonoUS: monoUS,
	}
	keyboard.done.Add(1)
	go keyboard.read(devices)
	if layout != nil {
		keyboard.startLayoutEvents()
	}
	return keyboard
}

// startLayoutEvents follows Hyprland's activelayout events so labels keep up
// with layout switches during the take.
func (k *Keyboard) startLayoutEvents() {
	path, ok := layoutSocketPath()
	if !ok {
		return
	}
	conn, err := net.DialTimeout("unix", path, 500*time.Millisecond)
	if err != nil {
		return
	}
	k.layoutConn = conn
	k.done.Add(1)
	go func() {
		defer k.done.Done()
		defer conn.Close()
		reader := bufio.NewReader(conn)
		for {
			line, err := reader.ReadString('\n')
			if err != nil {
				return
			}
			if keyboard, layout, ok := activeLayoutEvent(strings.TrimRight(line, "\r\n")); ok {
				k.layout.followKeyboardLayout(keyboard, layout)
			}
		}
	}()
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
	if k.layoutConn != nil {
		_ = k.layoutConn.Close()
	}
	k.done.Wait()
	for _, device := range k.devices {
		_ = device.Close()
	}
	k.writeMu.Lock()
	_ = k.writer.Flush()
	k.writeMu.Unlock()
	_ = k.output.Close()
}

// keyDevice is one keyboard's reader state. All keyboards share one reader
// loop so events are sorted by timestamp before the shared modifier state is
// consulted.
type keyDevice struct {
	file           *os.File
	dropped        map[uint16]bool
	kept           map[uint16]bool
	awaitingResync bool
	active         bool
}

// keyRecord is one parsed input event waiting to be handled in time order.
type keyRecord struct {
	device *keyDevice
	micros int64
	value  int32
	raw    []byte
	resync bool
	bits   [keyStateWords]uint64
	bitsOK bool
}

func (k *Keyboard) read(files []*os.File) {
	defer k.done.Done()
	devices := make([]*keyDevice, len(files))
	fds := make([]unix.PollFd, len(files))
	for index, file := range files {
		devices[index] = &keyDevice{
			file:    file,
			dropped: make(map[uint16]bool),
			kept:    make(map[uint16]bool),
			active:  true,
		}
		fds[index] = unix.PollFd{Fd: int32(file.Fd()), Events: unix.POLLIN}
	}
	defer func() {
		for _, device := range devices {
			if device.active {
				k.releaseDevice(device.dropped, device.kept)
				device.active = false
			}
		}
	}()
	buffer := make([]byte, inputEventSize*64)
	for {
		select {
		case <-k.stop:
			return
		default:
		}
		records := make([]keyRecord, 0, 16)
		// Wait up to 100ms for a keyboard, then keep draining for a short
		// grace window before consulting shared modifiers. A modifier release
		// on another keyboard can arrive just after that device's fd was
		// checked or cross CPUs slightly behind the event that woke the poll;
		// the drain gathers it before this batch is ordered and applied.
		wait := 100
		for {
			select {
			case <-k.stop:
				k.applyRecords(records)
				return
			default:
			}
			for index := range fds {
				fds[index].Revents = 0
			}
			if _, err := unix.Poll(fds, wait); err != nil {
				if errors.Is(err, unix.EINTR) {
					continue
				}
				return
			}
			wait = 5
			ready := false
			for index, device := range devices {
				if !device.active {
					continue
				}
				if fds[index].Revents&(unix.POLLERR|unix.POLLHUP|unix.POLLNVAL) != 0 {
					k.disconnectDevice(device, &records)
					fds[index].Fd = -1
					continue
				}
				if fds[index].Revents&unix.POLLIN == 0 {
					continue
				}
				count, err := unix.Read(int(fds[index].Fd), buffer)
				if err != nil {
					if errors.Is(err, unix.EINTR) || errors.Is(err, unix.EAGAIN) {
						continue
					}
					k.disconnectDevice(device, &records)
					fds[index].Fd = -1
					continue
				}
				if count == 0 {
					k.disconnectDevice(device, &records)
					fds[index].Fd = -1
					continue
				}
				ready = true
				k.collect(device, buffer[:count], &records)
			}
			if !ready {
				break
			}
		}
		k.applyRecords(records)
	}
}

// collect parses a device's read into timestamped records without changing
// the shared modifier state.
func (k *Keyboard) collect(device *keyDevice, data []byte, records *[]keyRecord) {
	for offset := 0; offset+inputEventSize <= len(data); offset += inputEventSize {
		raw := data[offset : offset+inputEventSize]
		eventType := binary.NativeEndian.Uint16(raw[16:])
		code := binary.NativeEndian.Uint16(raw[18:])
		if eventType == evSyn && code == synDropped {
			// Events after SYN_DROPPED until SYN_REPORT are incomplete.
			device.awaitingResync = true
			continue
		}
		if device.awaitingResync {
			if eventType == evSyn && code == synReport {
				bits, ok := keyDownBits(device.file)
				*records = append(*records, keyRecord{
					device: device,
					micros: k.eventTimeMicros(raw),
					resync: true,
					bits:   bits,
					bitsOK: ok,
				})
				device.awaitingResync = false
			}
			continue
		}
		if eventType != evKey {
			continue
		}
		value := int32(binary.NativeEndian.Uint32(raw[20:]))
		if value != 0 && value != 1 {
			continue
		}
		*records = append(*records, keyRecord{
			device: device,
			micros: k.eventTimeMicros(raw),
			value:  value,
			// The reader reuses one buffer for every keyboard in the poll
			// pass, so keep this device's bytes alive until handle runs.
			raw: append([]byte(nil), raw...),
		})
	}
}

// applyRecords orders every device's events in one drained poll batch by their
// press time before checking shared modifiers or writing the log.
func (k *Keyboard) applyRecords(records []keyRecord) {
	if len(records) == 0 {
		return
	}
	sort.SliceStable(records, func(i, j int) bool {
		left, right := records[i], records[j]
		if left.micros != right.micros {
			return left.micros < right.micros
		}
		// A release at the same instant as another device's press must run
		// first so a released shortcut cannot keep typing classified as one.
		return recordRank(left) < recordRank(right)
	})
	for _, record := range records {
		if record.resync {
			k.resyncKeys(record.bits, record.bitsOK, record.device.dropped, record.device.kept, record.micros)
			continue
		}
		k.handle(record.raw, record.device.dropped, record.device.kept)
	}
}

func recordRank(record keyRecord) int {
	if record.resync {
		return 1
	}
	if record.value == 0 {
		return 0
	}
	return 2
}

func (k *Keyboard) handle(raw []byte, dropped, kept map[uint16]bool) {
	eventType := binary.NativeEndian.Uint16(raw[16:])
	code := binary.NativeEndian.Uint16(raw[18:])
	value := int32(binary.NativeEndian.Uint32(raw[20:]))
	if eventType != evKey || value == 2 {
		return
	}
	micros := k.eventTimeMicros(raw)
	info := k.infoFor(code)
	modifier := info.modifier

	switch value {
	case 1:
		if modifier == "shift" || modifier == "altgr" || modifier == "caps" {
			k.addMod(modifier)
			dropped[code] = true
			return
		}
		if modifier == "ctrl" || modifier == "alt" || modifier == "meta" {
			k.write(down(k, micros, code, info))
			k.addMod(modifier)
			kept[code] = true
			return
		}
		if info.printable && !k.shortcutHeld() {
			dropped[code] = true
			return
		}
		if !k.shortcutAllowed(code) {
			dropped[code] = true
			return
		}
		k.write(down(k, micros, code, info))
		kept[code] = true
	case 0:
		if modifier != "" {
			k.removeMod(modifier)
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

// resyncKeys reconciles the tracked keys with the kernel's current key state.
// A lost modifier release must not leave shortcutHeld true for later typing.
func (k *Keyboard) resyncKeys(bits [keyStateWords]uint64, ok bool, dropped, kept map[uint16]bool, micros int64) {
	if !ok {
		// Without the kernel state, forget every held shortcut so ordinary
		// typing is filtered until the keys are pressed again.
		k.clearMods()
		for code := range dropped {
			delete(dropped, code)
		}
		for code := range kept {
			k.write(keyEvent{TUS: micros, State: "up", Code: int(code)})
			delete(kept, code)
		}
		return
	}
	for code := range dropped {
		if hasKeyDown(bits, code) {
			continue
		}
		if info := k.infoFor(code); info.modifier != "" {
			k.removeMod(info.modifier)
		}
		delete(dropped, code)
	}
	for code := range kept {
		if hasKeyDown(bits, code) {
			continue
		}
		if info := k.infoFor(code); info.modifier != "" {
			k.removeMod(info.modifier)
		}
		k.write(keyEvent{TUS: micros, State: "up", Code: int(code)})
		delete(kept, code)
	}
	for code := uint16(0); int(code) < keyStateWords*64; code++ {
		if !hasKeyDown(bits, code) || dropped[code] || kept[code] {
			continue
		}
		info := k.infoFor(code)
		if info.modifier != "" {
			k.addMod(info.modifier)
		}
		// Never log a key discovered only after the queue overflowed: its
		// down event may have been a typed character or a shortcut's modifier.
		dropped[code] = true
	}
}

func (k *Keyboard) clearMods() {
	k.modsMu.Lock()
	k.mods = make(map[string]int)
	k.modsMu.Unlock()
}

// disconnectDevice drops a disconnected keyboard's queued records and releases
// its held keys. Applying a queued press after releaseDevice would restore its
// modifier in the shared map, so plain typing that follows would be saved.
func (k *Keyboard) disconnectDevice(device *keyDevice, records *[]keyRecord) {
	kept := make([]keyRecord, 0, len(*records))
	for _, record := range *records {
		if record.device != device {
			kept = append(kept, record)
		}
	}
	*records = kept
	k.releaseDevice(device.dropped, device.kept)
	device.active = false
}

// releaseDevice drops this keyboard's held keys when its reader exits, so an
// unplugged keyboard cannot leave a shortcut modifier held for another reader.
func (k *Keyboard) releaseDevice(dropped, kept map[uint16]bool) {
	stopping := false
	select {
	case <-k.stop:
		stopping = true
	default:
	}
	var micros int64
	if !stopping {
		micros = monotonicMicros()
	}
	for code := range dropped {
		if info := k.infoFor(code); info.modifier != "" {
			k.removeMod(info.modifier)
		}
		delete(dropped, code)
	}
	for code := range kept {
		if info := k.infoFor(code); info.modifier != "" {
			k.removeMod(info.modifier)
		}
		if micros > 0 {
			k.write(keyEvent{TUS: micros, State: "up", Code: int(code)})
		}
		delete(kept, code)
	}
}

// infoFor combines the US scancode fallback with the active layout's label,
// typing decision, and modifier. Without a resolved layout no label is stored;
// the editor then names the key from its libevdev name.
func (k *Keyboard) infoFor(code uint16) keyInfo {
	info := keyFor(code)
	info.label = ""
	if k.layout == nil {
		return info
	}
	label, typing, modifier, ok := k.layout.key(code)
	if !ok {
		return info
	}
	info.label = label
	info.printable = typing
	info.modifier = modifier
	return info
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

func (k *Keyboard) addMod(modifier string) {
	k.modsMu.Lock()
	if k.mods == nil {
		k.mods = make(map[string]int)
	}
	k.mods[modifier]++
	k.modsMu.Unlock()
}

func (k *Keyboard) removeMod(modifier string) {
	k.modsMu.Lock()
	if k.mods[modifier] > 1 {
		k.mods[modifier]--
	} else {
		delete(k.mods, modifier)
	}
	k.modsMu.Unlock()
}

func (k *Keyboard) shortcutHeld() bool {
	k.modsMu.Lock()
	defer k.modsMu.Unlock()
	return k.mods["ctrl"] > 0 || k.mods["alt"] > 0 || k.mods["meta"] > 0
}

// shortcutAllowed reports whether this key and modifier state is one of the
// active Hyprland/Omarchy keybindings. A keyboard constructed without a bind
// set (the unit tests) keeps the old unfiltered behavior.
func (k *Keyboard) shortcutAllowed(code uint16) bool {
	if k.binds == nil {
		return true
	}
	k.modsMu.Lock()
	mask := shortcutModifierMask(k.mods)
	k.modsMu.Unlock()
	return k.binds.allows(k.layout, code, mask)
}

func (k *Keyboard) modifierNames() []string {
	k.modsMu.Lock()
	defer k.modsMu.Unlock()
	names := make([]string, 0, 4)
	for _, name := range []string{"ctrl", "shift", "alt", "meta"} {
		if k.mods[name] > 0 {
			names = append(names, name)
		}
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
	evSyn          = 0x00
	evKey          = 0x01
	evRel          = 0x02
	evAbs          = 0x03
	synReport      = 0x00
	synDropped     = 0x03
	relX           = 0x00
	absX           = 0x00
	inputEventSize = 24
	keyA           = 30
	keyEsc         = 1
	// KEY_MAX is 0x2ff; twelve 64-bit words cover all key codes.
	keyStateWords = 12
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

// keyDownBits reads EVIOCGKEY: one bit per key code currently held.
func keyDownBits(file *os.File) ([keyStateWords]uint64, bool) {
	var bits [keyStateWords]uint64
	length := uint64(unsafe.Sizeof(bits))
	request := (uint64(2) << 30) | (length << 16) | (uint64('E') << 8) | 0x18
	_, _, errno := unix.Syscall(
		unix.SYS_IOCTL,
		file.Fd(),
		uintptr(request),
		uintptr(unsafe.Pointer(&bits[0])),
	)
	if errno != 0 {
		return bits, false
	}
	return bits, true
}

func hasKeyDown(bits [keyStateWords]uint64, code uint16) bool {
	word := int(code) / 64
	bit := uint(code) % 64
	if word < 0 || word >= len(bits) {
		return false
	}
	return bits[word]&(1<<bit) != 0
}
