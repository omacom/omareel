package bundle

import "sort"

// PauseSpan is one pause interval on the bundle's CLOCK_MONOTONIC clock.
type PauseSpan struct {
	StartUS int64
	EndUS   int64
}

// normalizePauses sorts pause spans and merges overlaps so every track can
// subtract each paused instant exactly once.
func normalizePauses(pauses []PauseSpan) []PauseSpan {
	spans := make([]PauseSpan, 0, len(pauses))
	for _, span := range pauses {
		if span.StartUS <= 0 || span.EndUS <= span.StartUS {
			continue
		}
		spans = append(spans, span)
	}
	if len(spans) == 0 {
		return nil
	}
	sort.Slice(spans, func(i, j int) bool { return spans[i].StartUS < spans[j].StartUS })
	merged := []PauseSpan{spans[0]}
	for _, span := range spans[1:] {
		last := &merged[len(merged)-1]
		if span.StartUS <= last.EndUS {
			if span.EndUS > last.EndUS {
				last.EndUS = span.EndUS
			}
			continue
		}
		merged = append(merged, span)
	}
	return merged
}

// shiftPauseTime removes paused intervals from a monotonic timestamp. It
// reports whether the original time was inside a pause, in which case the
// returned time is the active time where that pause began.
func shiftPauseTime(t int64, pauses []PauseSpan) (int64, bool) {
	var shift int64
	for _, span := range pauses {
		if t <= span.StartUS {
			break
		}
		if t < span.EndUS {
			return span.StartUS - shift, true
		}
		shift += span.EndUS - span.StartUS
	}
	return t - shift, false
}
