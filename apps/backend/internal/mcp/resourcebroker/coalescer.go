// Move coalescing by step-transition identity.
//
// A step move publishes three task events, in this order, through the per-task
// FIFO publication queue: task.updated, task.state_changed (only when the state
// actually changed), and task.moved. A state-preserving move publishes only
// task.updated and task.moved.
//
// The broker treats the move's state change as the notification for that change
// and suppresses the paired task.moved, which carries no information the client
// did not already receive. The key is the task's `step_transition_id`, which is
// unique per move: a second task.moved with the same transition is impossible.
//
// A state change is never suppressed. That is what makes a state-preserving
// move followed by a real state change (including a later completion or
// failure) notify twice, once per real change: the move itself, then the state.
// It also means the broker never loses a change when another synchronous
// subscriber reorders the pair; in that rare case the client receives two
// notifications for one move instead of zero.
//
// A wall-clock window plays no part: a pair delayed arbitrarily still coalesces,
// and a later state change is still delivered.
package resourcebroker

// maxCoalescedTasks bounds the per-task coalescing memory. On overflow the map
// is reset, which can cost at most one duplicate notification — never a lost
// change, because the reset only forgets which transition already notified.
const maxCoalescedTasks = 4096

// moveEpisode records what one task's current step transition has already
// notified.
type moveEpisode struct {
	transitionID string
	// stateSeen reports that this transition's state change was already
	// delivered, so the matching task.moved is its partner and adds nothing.
	stateSeen bool
}

// coalescer is worker-owned: it is created by run and touched by no other
// goroutine.
type coalescer struct {
	byTask map[string]*moveEpisode
}

func newCoalescer() *coalescer {
	return &coalescer{byTask: make(map[string]*moveEpisode)}
}

// shouldSuppress reports whether change is the task.moved partner of a state
// change that already notified for this transition.
func (c *coalescer) shouldSuppress(change taskChange) bool {
	if change.transitionID == "" {
		// No move identity to coalesce on (for example the clarification
		// trigger). Deliver as its own change.
		return false
	}
	if change.kind != changeKindState && change.kind != changeKindMoved {
		return false
	}
	episode, ok := c.byTask[change.taskID]
	if !ok || episode.transitionID != change.transitionID {
		if len(c.byTask) >= maxCoalescedTasks {
			c.byTask = make(map[string]*moveEpisode)
		}
		episode = &moveEpisode{transitionID: change.transitionID}
		c.byTask[change.taskID] = episode
	}
	if change.kind == changeKindMoved {
		// Only the move's step event is droppable, and only when its own state
		// change already notified.
		return episode.stateSeen
	}
	// A state change is always delivered: it is the notification for either the
	// move's state change or a later, independent change in the same step.
	episode.stateSeen = true
	return false
}
