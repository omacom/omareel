package bundle

import (
	"encoding/binary"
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
