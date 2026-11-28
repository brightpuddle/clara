package agents

// sessionTransitions is the single source of truth for legal session lifecycle
// moves. A move from a state to itself (for example a new failure reason) is always
// allowed and is not listed. Closed is terminal.
//
//	starting ─► idle ◄──► running ◄──► blocked
//	   │         │           │            │
//	   └─────────┴─► failed ◄┴────────────┘   (failed ─► idle on a successful restart)
//	any non-closed state ─► closed
var sessionTransitions = map[SessionState][]SessionState{
	StateStarting: {StateIdle, StateFailed, StateClosed},
	StateIdle:     {StateRunning, StateBlocked, StateFailed, StateClosed},
	StateRunning:  {StateIdle, StateBlocked, StateFailed, StateClosed},
	StateBlocked:  {StateIdle, StateRunning, StateFailed, StateClosed},
	StateFailed:   {StateIdle, StateClosed},
	StateClosed:   {},
}

// CanTransition reports whether a session may move from one state to another.
func CanTransition(from, to SessionState) bool {
	if from == to {
		return from.Valid()
	}
	for _, next := range sessionTransitions[from] {
		if next == to {
			return true
		}
	}
	return false
}
