package agents

import "testing"

var allStates = []SessionState{
	StateStarting, StateIdle, StateRunning, StateBlocked, StateFailed, StateClosed,
}

func TestCanTransition(t *testing.T) {
	legal := map[[2]SessionState]bool{}
	for from, tos := range sessionTransitions {
		for _, to := range tos {
			legal[[2]SessionState{from, to}] = true
		}
	}
	for _, from := range allStates {
		for _, to := range allStates {
			want := from == to || legal[[2]SessionState{from, to}]
			if got := CanTransition(from, to); got != want {
				t.Errorf("CanTransition(%s, %s) = %v, want %v", from, to, got, want)
			}
		}
	}
}

func TestSessionTransitionsAreComplete(t *testing.T) {
	for _, s := range allStates {
		if _, ok := sessionTransitions[s]; !ok {
			t.Errorf("state %q has no entry in sessionTransitions", s)
		}
	}
	for from, tos := range sessionTransitions {
		if !from.Valid() {
			t.Errorf("sessionTransitions has unknown source state %q", from)
		}
		for _, to := range tos {
			if !to.Valid() {
				t.Errorf("%s -> unknown state %q", from, to)
			}
		}
	}
}

func TestClosedIsTerminal(t *testing.T) {
	for _, to := range allStates {
		if to != StateClosed && CanTransition(StateClosed, to) {
			t.Errorf("closed -> %s must be illegal", to)
		}
	}
	if CanTransition("bogus", StateIdle) || CanTransition(StateIdle, "bogus") {
		t.Error("unknown states must never transition")
	}
}
