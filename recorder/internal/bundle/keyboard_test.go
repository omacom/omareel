package bundle

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"strings"
	"testing"
)

func eventBytes(seconds, micros int64) []byte {
	raw := make([]byte, inputEventSize)
	binary.NativeEndian.PutUint64(raw[0:], uint64(seconds))
	binary.NativeEndian.PutUint64(raw[8:], uint64(micros))
	return raw
}

func TestKeyboardEventTimesUseTheBundlesMonotonicClock(t *testing.T) {
	const monoStart = int64(9_794_000_000)
	const realStart = int64(1_797_100_000_000_000)
	keyboard := &Keyboard{clockMonoUS: monoStart, clockRealUS: realStart}

	// A realtime-stamped event 1.5 s after the start lands on the bundle's
	// monotonic timeline.
	realEvent := realStart + 1_500_000
	got := keyboard.eventTimeMicros(eventBytes(realEvent/1_000_000, realEvent%1_000_000))
	if want := monoStart + 1_500_000; got != want {
		t.Errorf("realtime event = %d, want %d", got, want)
	}

	// A kernel that already stamps events with CLOCK_MONOTONIC passes through.
	monoEvent := monoStart + 2_000_000
	got = keyboard.eventTimeMicros(eventBytes(monoEvent/1_000_000, monoEvent%1_000_000))
	if got != monoEvent {
		t.Errorf("monotonic event = %d, want %d", got, monoEvent)
	}
}

func keyInputBytes(eventType, code uint16, value int32) []byte {
	raw := make([]byte, inputEventSize)
	binary.NativeEndian.PutUint16(raw[16:], eventType)
	binary.NativeEndian.PutUint16(raw[18:], code)
	binary.NativeEndian.PutUint32(raw[20:], uint32(value))
	return raw
}

func keyInputMicros(micros int64, code uint16, value int32) []byte {
	raw := keyInputBytes(evKey, code, value)
	binary.NativeEndian.PutUint64(raw[0:], uint64(micros/1_000_000))
	binary.NativeEndian.PutUint64(raw[8:], uint64(micros%1_000_000))
	return raw
}

func TestKeyboardCollectCopiesEventsBeforeTheReadBufferIsReused(t *testing.T) {
	var output bytes.Buffer
	keyboard := &Keyboard{writer: bufio.NewWriter(&output), mods: make(map[string]int)}
	first := &keyDevice{dropped: map[uint16]bool{}, kept: map[uint16]bool{}}
	second := &keyDevice{dropped: map[uint16]bool{}, kept: map[uint16]bool{}}
	keyboard.handle(keyInputMicros(500, 29, 1), first.dropped, first.kept)

	// One poll pass collects both devices from the same reused read buffer.
	shared := make([]byte, inputEventSize)
	var records []keyRecord
	copy(shared, keyInputMicros(1_000, 29, 0))
	keyboard.collect(first, shared, &records)
	copy(shared, keyInputMicros(2_000, keyA, 1))
	keyboard.collect(second, shared, &records)
	keyboard.applyRecords(records)
	_ = keyboard.writer.Flush()
	if strings.Contains(output.String(), `"code":30`) {
		t.Fatalf("reused buffer hid Ctrl's release and saved typed text: %q", output.String())
	}
	lines := strings.Split(strings.TrimSpace(output.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("key log = %q, want Ctrl down and up", output.String())
	}
}

func TestKeyboardOrdersEventsAcrossDevicesByPressTime(t *testing.T) {
	t.Run("release before later typing", func(t *testing.T) {
		var output bytes.Buffer
		keyboard := &Keyboard{writer: bufio.NewWriter(&output), mods: make(map[string]int)}
		first := &keyDevice{dropped: map[uint16]bool{}, kept: map[uint16]bool{}}
		second := &keyDevice{dropped: map[uint16]bool{}, kept: map[uint16]bool{}}

		// The text reader delivered its event first, but Ctrl was already released.
		records := []keyRecord{
			{device: second, micros: 3_000, value: 1, raw: keyInputMicros(3_000, keyA, 1)},
			{device: first, micros: 1_000, value: 1, raw: keyInputMicros(1_000, 29, 1)},
			{device: first, micros: 2_000, value: 0, raw: keyInputMicros(2_000, 29, 0)},
		}
		keyboard.applyRecords(records)
		_ = keyboard.writer.Flush()
		if strings.Contains(output.String(), `"code":30`) {
			t.Fatalf("typed key was logged after Ctrl released on another keyboard: %q", output.String())
		}
		lines := strings.Split(strings.TrimSpace(output.String()), "\n")
		if len(lines) != 2 {
			t.Fatalf("key log = %q, want only Ctrl down and up", output.String())
		}
	})

	t.Run("release before same-instant typing", func(t *testing.T) {
		var output bytes.Buffer
		keyboard := &Keyboard{writer: bufio.NewWriter(&output), mods: make(map[string]int)}
		first := &keyDevice{dropped: map[uint16]bool{}, kept: map[uint16]bool{}}
		second := &keyDevice{dropped: map[uint16]bool{}, kept: map[uint16]bool{}}

		keyboard.handle(keyInputMicros(3_500, 29, 1), first.dropped, first.kept)
		records := []keyRecord{
			{device: second, micros: 4_000, value: 1, raw: keyInputMicros(4_000, keyA, 1)},
			{device: first, micros: 4_000, value: 0, raw: keyInputMicros(4_000, 29, 0)},
		}
		keyboard.applyRecords(records)
		_ = keyboard.writer.Flush()
		if strings.Contains(output.String(), `"code":30`) {
			t.Fatalf("same-timestamp typing was logged as a shortcut: %q", output.String())
		}
		if !strings.Contains(output.String(), `"code":29`) {
			t.Fatalf("Ctrl events were dropped: %q", output.String())
		}
	})
}

func TestUnknownKeysAreTreatedAsTyping(t *testing.T) {
	if info := keyFor(86); !info.printable {
		t.Fatalf("unresolved key 86 = %+v, want printable so it is filtered", info)
	}
	var output bytes.Buffer
	keyboard := &Keyboard{writer: bufio.NewWriter(&output), mods: make(map[string]int)}
	dropped := map[uint16]bool{}
	kept := map[uint16]bool{}
	for _, value := range []int32{1, 0} {
		keyboard.handle(keyInputBytes(evKey, 86, value), dropped, kept)
	}
	_ = keyboard.writer.Flush()
	if output.Len() != 0 {
		t.Fatalf("unknown typed key was logged without a shortcut: %q", output.String())
	}

	// With a shortcut modifier held the same unresolved key is still saved.
	keyboard.handle(keyInputBytes(evKey, 29, 1), dropped, kept)
	keyboard.handle(keyInputBytes(evKey, 86, 1), dropped, kept)
	keyboard.handle(keyInputBytes(evKey, 86, 0), dropped, kept)
	keyboard.handle(keyInputBytes(evKey, 29, 0), dropped, kept)
	_ = keyboard.writer.Flush()
	if !strings.Contains(output.String(), `"code":86`) {
		t.Fatalf("shortcut with unresolved key was dropped: %q", output.String())
	}
}

func TestKeyboardResyncDropsLostModifierRelease(t *testing.T) {
	var output bytes.Buffer
	keyboard := &Keyboard{writer: bufio.NewWriter(&output), mods: make(map[string]int)}
	dropped := map[uint16]bool{}
	kept := map[uint16]bool{}

	// Ctrl down, then its release is lost by an input queue overflow.
	keyboard.handle(keyInputBytes(evKey, 29, 1), dropped, kept)
	if !keyboard.shortcutHeld() {
		t.Fatal("Ctrl down did not mark a shortcut held")
	}
	keyboard.resyncKeys([keyStateWords]uint64{}, true, dropped, kept, 2_000_000)
	if keyboard.shortcutHeld() {
		t.Fatal("resync kept a lost Ctrl release")
	}
	if _, ok := kept[29]; ok {
		t.Fatal("resync kept the released Ctrl tracked")
	}

	// Plain typing after the overflow must still be filtered out.
	keyboard.handle(keyInputBytes(evKey, 30, 1), dropped, kept)
	keyboard.handle(keyInputBytes(evKey, 30, 0), dropped, kept)
	_ = keyboard.writer.Flush()
	lines := strings.Split(strings.TrimSpace(output.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("key log = %q, want only the Ctrl down/up", output.String())
	}
	if !strings.Contains(lines[0], `"code":29`) || !strings.Contains(lines[1], `"state":"up"`) {
		t.Fatalf("key log = %q, want Ctrl down then up", output.String())
	}
}

func TestKeyboardResyncRestoresActuallyHeldModifiers(t *testing.T) {
	var output bytes.Buffer
	keyboard := &Keyboard{writer: bufio.NewWriter(&output), mods: make(map[string]int)}
	dropped := map[uint16]bool{}
	kept := map[uint16]bool{}
	var bits [keyStateWords]uint64
	bits[29/64] |= 1 << (29 % 64)

	keyboard.resyncKeys(bits, true, dropped, kept, 2_000_000)
	if !keyboard.shortcutHeld() {
		t.Fatal("resync did not restore the held Ctrl")
	}
	keyboard.handle(keyInputBytes(evKey, 29, 0), dropped, kept)
	if keyboard.shortcutHeld() {
		t.Fatal("Ctrl release after resync did not clear the shortcut")
	}
}

func TestKeyboardDisconnectDropsQueuedPressFromDisconnectedDevice(t *testing.T) {
	var output bytes.Buffer
	keyboard := &Keyboard{writer: bufio.NewWriter(&output), mods: make(map[string]int)}
	first := &keyDevice{dropped: map[uint16]bool{}, kept: map[uint16]bool{}, active: true}
	second := &keyDevice{dropped: map[uint16]bool{}, kept: map[uint16]bool{}, active: true}

	var records []keyRecord
	keyboard.collect(first, keyInputMicros(1_000, 29, 1), &records)
	keyboard.disconnectDevice(first, &records)
	if len(records) != 0 {
		t.Fatalf("queued records from disconnected keyboard survived: %#v", records)
	}
	if first.active {
		t.Fatal("disconnected keyboard stayed active")
	}
	keyboard.applyRecords(records)
	if keyboard.shortcutHeld() {
		t.Fatal("disconnected keyboard restored Ctrl after release")
	}
	// Plain typing on another keyboard must stay filtered after the disconnect.
	keyboard.handle(keyInputMicros(2_000, keyA, 1), second.dropped, second.kept)
	keyboard.handle(keyInputMicros(3_000, keyA, 0), second.dropped, second.kept)
	_ = keyboard.writer.Flush()
	if strings.Contains(output.String(), `"code":30`) {
		t.Fatalf("typed key was logged after the modifier keyboard disconnected: %q", output.String())
	}
}

func TestKeyboardReleaseDeviceClearsHeldModifiers(t *testing.T) {
	var output bytes.Buffer
	keyboard := &Keyboard{writer: bufio.NewWriter(&output), mods: make(map[string]int)}
	dropped := map[uint16]bool{}
	kept := map[uint16]bool{}
	keyboard.handle(keyInputBytes(evKey, 29, 1), dropped, kept)
	if !keyboard.shortcutHeld() {
		t.Fatal("Ctrl down did not mark a shortcut held")
	}
	keyboard.releaseDevice(dropped, kept)
	if keyboard.shortcutHeld() {
		t.Fatal("disconnected keyboard left Ctrl held")
	}
	if len(dropped) != 0 || len(kept) != 0 {
		t.Fatalf("device key state survived release: dropped=%v kept=%v", dropped, kept)
	}
	// Another keyboard's plain typing must stay filtered after the disconnect.
	keyboard.handle(keyInputBytes(evKey, 30, 1), dropped, kept)
	keyboard.handle(keyInputBytes(evKey, 30, 0), dropped, kept)
	_ = keyboard.writer.Flush()
	if strings.Contains(output.String(), `"code":30`) {
		t.Fatalf("typed key was logged after the modifier keyboard disconnected: %q", output.String())
	}
}
