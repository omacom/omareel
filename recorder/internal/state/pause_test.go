package state

import "testing"

func TestPauseSpansOpenAndClose(t *testing.T) {
	take := TakeState{}
	take.BeginPause(1_000_000)
	take.EndPause(2_500_000)
	take.BeginPause(3_000_000)
	if len(take.Pauses) != 2 {
		t.Fatalf("pauses = %+v, want two spans", take.Pauses)
	}
	if take.Pauses[0].StartUS != 1_000_000 || take.Pauses[0].EndUS != 2_500_000 {
		t.Fatalf("first pause = %+v", take.Pauses[0])
	}
	if take.Pauses[1].StartUS != 3_000_000 || take.Pauses[1].EndUS != 0 {
		t.Fatalf("open pause = %+v", take.Pauses[1])
	}
	take.EndPause(4_000_000)
	if take.Pauses[1].EndUS != 4_000_000 {
		t.Fatalf("closed pause = %+v", take.Pauses[1])
	}
}
