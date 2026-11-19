package resourcebroker

import (
	"context"
	"expvar"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/kandev/kandev/internal/common/logger"
	"github.com/kandev/kandev/internal/events"
	"github.com/kandev/kandev/internal/events/bus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Acceptance tests for the broker half of the MCP task-state resource channel
// (docs/specs/tasks/system-design/mcp-task-state-resources.md).
//
// A9 (each trigger produces one notification) and A10 (one move, one
// notification — including a delayed pair) run through a real MemoryEventBus, so
// the subscription wiring and the coalescing identity are exercised, not
// simulated. The end-to-end A6 move under backpressure lives in
// internal/task/service, where the real move fixture is; the queue-bound and
// drop-accounting halves live here.

const (
	brokerTestTaskID = "8d9f85f8-1ce0-49e8-bdc5-b607818f8552"
	brokerTestWait   = 2 * time.Second
	brokerQuietWait  = 300 * time.Millisecond
)

// recordingExternal records deliveries and the drop accounting it reports, and
// can hold the worker in delivery to simulate a busy surface.
type recordingExternal struct {
	mu       sync.Mutex
	uris     []string
	started  chan struct{}
	release  chan struct{}
	startOne sync.Once
	// dropped is the per-call drop count this surface reports.
	dropped int
}

func newRecordingExternal() *recordingExternal {
	return &recordingExternal{started: make(chan struct{})}
}

// newBlockingExternal holds the worker inside its first delivery until the test
// releases it, which is how the queue is forced full.
func newBlockingExternal() *recordingExternal {
	external := newRecordingExternal()
	external.release = make(chan struct{})
	return external
}

func (r *recordingExternal) NotifyResource(uri string) (delivered, dropped int) {
	r.startOne.Do(func() { close(r.started) })
	if r.release != nil {
		<-r.release
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.uris = append(r.uris, uri)
	return 1, r.dropped
}

func (r *recordingExternal) delivered() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.uris...)
}

// recordingSessions records per-task session fan-outs and their accounting.
type recordingSessions struct {
	mu      sync.Mutex
	taskIDs []string
	uris    []string
	dropped int
	failed  int
}

func (r *recordingSessions) NotifyMCPResourceForTask(_ context.Context, taskID, uri string) (delivered, dropped, failed int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.taskIDs = append(r.taskIDs, taskID)
	r.uris = append(r.uris, uri)
	return 1, r.dropped, r.failed
}

func (r *recordingSessions) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.taskIDs)
}

func (r *recordingSessions) snapshot() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.taskIDs...)
}

func newBrokerTestBus(t *testing.T) *bus.MemoryEventBus {
	t.Helper()
	return bus.NewMemoryEventBus(brokerTestLogger(t))
}

func brokerTestLogger(t *testing.T) *logger.Logger {
	t.Helper()
	log, err := logger.NewLogger(logger.LoggingConfig{Level: "error", Format: "console"})
	require.NoError(t, err)
	return log
}

func startBroker(t *testing.T, opts Options) *Broker {
	t.Helper()
	if opts.Logger == nil {
		opts.Logger = brokerTestLogger(t)
	}
	broker := New(opts)
	require.NoError(t, broker.Start(context.Background()))
	t.Cleanup(broker.Stop)
	return broker
}

func publishTaskEvent(t *testing.T, eventBus bus.EventBus, eventType string, data map[string]interface{}) {
	t.Helper()
	require.NoError(t, eventBus.Publish(context.Background(), eventType, bus.NewEvent(eventType, "test", data)))
}

// awaitSessionDeliveries waits for the in-session surface, which the worker
// reaches after the external one.
func awaitSessionDeliveries(t *testing.T, sessions *recordingSessions, want int) {
	t.Helper()
	deadline := time.Now().Add(brokerTestWait)
	for time.Now().Before(deadline) {
		if sessions.count() >= want {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %d session deliveries, got %d", want, sessions.count())
}

func awaitDeliveries(t *testing.T, external *recordingExternal, want int) []string {
	t.Helper()
	deadline := time.Now().Add(brokerTestWait)
	for time.Now().Before(deadline) {
		if delivered := external.delivered(); len(delivered) >= want {
			return delivered
		}
		time.Sleep(5 * time.Millisecond)
	}
	return external.delivered()
}

func TestAcceptanceA9EachTriggerDeliversOneNotification(t *testing.T) {
	external := newRecordingExternal()
	sessions := &recordingSessions{}
	eventBus := newBrokerTestBus(t)
	startBroker(t, Options{
		Bus:      eventBus,
		External: external,
		Sessions: sessions,
		ClarificationTaskID: func(data map[string]interface{}) (string, bool) {
			taskID, ok := data["task_id"].(string)
			return taskID, ok && data["type"] == "clarification_request"
		},
	})

	triggers := []struct {
		name      string
		eventType string
		data      map[string]interface{}
	}{
		{"step move", events.TaskMoved, map[string]interface{}{
			"task_id": brokerTestTaskID, "step_transition_id": int64(1),
		}},
		{"state change", events.TaskStateChanged, map[string]interface{}{
			"task_id": brokerTestTaskID, "step_transition_id": int64(2), "state": "IN_PROGRESS",
		}},
		{"clarification question", events.MessageAdded, map[string]interface{}{
			"task_id": brokerTestTaskID, "type": "clarification_request", "requests_input": true,
		}},
		{"terminal state", events.TaskStateChanged, map[string]interface{}{
			"task_id": brokerTestTaskID, "step_transition_id": int64(3), "state": "COMPLETED",
		}},
	}

	for index, trigger := range triggers {
		publishTaskEvent(t, eventBus, trigger.eventType, trigger.data)
		delivered := awaitDeliveries(t, external, index+1)
		require.Len(t, delivered, index+1, "trigger %q must produce one notification", trigger.name)
		assert.Equal(t, TaskURI(brokerTestTaskID), delivered[index], trigger.name)
		awaitSessionDeliveries(t, sessions, index+1)
	}
	assert.Equal(t, []string{brokerTestTaskID, brokerTestTaskID, brokerTestTaskID, brokerTestTaskID},
		sessions.snapshot(), "each trigger must reach the in-session surface exactly once")
}

func TestAcceptanceA10OneMoveOneNotification(t *testing.T) {
	external := newRecordingExternal()
	eventBus := newBrokerTestBus(t)
	startBroker(t, Options{Bus: eventBus, External: external})

	// A move publishes task.state_changed and then task.moved for the same step
	// transition (MoveTask's own order).
	publishTaskEvent(t, eventBus, events.TaskStateChanged, map[string]interface{}{
		"task_id": brokerTestTaskID, "step_transition_id": int64(1), "state": "IN_PROGRESS",
	})
	publishTaskEvent(t, eventBus, events.TaskMoved, map[string]interface{}{
		"task_id": brokerTestTaskID, "step_transition_id": int64(1),
	})

	delivered := awaitDeliveries(t, external, 1)
	require.Len(t, delivered, 1, "one move must notify once")
	time.Sleep(brokerQuietWait)
	assert.Len(t, external.delivered(), 1, "the pair must coalesce into a single notification")
}

// TestAcceptanceA10DelayedPairOneNotification is the case a wall-clock window
// could not handle: another synchronous subscriber holds the bus between the two
// publishes of one move, so task.moved arrives long after the state change was
// delivered. Coalescing on the move's transition identity still yields one
// notification.
func TestAcceptanceA10DelayedPairOneNotification(t *testing.T) {
	external := newRecordingExternal()
	eventBus := newBrokerTestBus(t)
	startBroker(t, Options{Bus: eventBus, External: external})

	publishTaskEvent(t, eventBus, events.TaskStateChanged, map[string]interface{}{
		"task_id": brokerTestTaskID, "step_transition_id": int64(41), "state": "IN_PROGRESS",
	})
	require.Len(t, awaitDeliveries(t, external, 1), 1)

	// The delay is far longer than any coalescing window the broker could
	// reasonably use.
	time.Sleep(brokerQuietWait)
	publishTaskEvent(t, eventBus, events.TaskMoved, map[string]interface{}{
		"task_id": brokerTestTaskID, "step_transition_id": int64(41),
	})
	time.Sleep(brokerQuietWait)
	assert.Len(t, external.delivered(), 1,
		"the delayed partner of one move must not notify twice")
}

// TestStatePreservingMoveThenStateChangeNotifies is the regression for a
// state-preserving move: MoveTask publishes only task.moved when the state did
// not change, so the transition has no state change of its own. The next real
// state change in that step must still notify — never be mistaken for the
// move's partner.
func TestStatePreservingMoveThenStateChangeNotifies(t *testing.T) {
	external := newRecordingExternal()
	eventBus := newBrokerTestBus(t)
	startBroker(t, Options{Bus: eventBus, External: external})

	publishTaskEvent(t, eventBus, events.TaskMoved, map[string]interface{}{
		"task_id": brokerTestTaskID, "step_transition_id": int64(77),
	})
	require.Len(t, awaitDeliveries(t, external, 1), 1)

	publishTaskEvent(t, eventBus, events.TaskStateChanged, map[string]interface{}{
		"task_id": brokerTestTaskID, "step_transition_id": int64(77), "state": "IN_PROGRESS",
	})
	delivered := awaitDeliveries(t, external, 2)
	require.Len(t, delivered, 2, "a state-preserving move must not swallow the next state change")

	// A terminal change in the same step is a third real change.
	publishTaskEvent(t, eventBus, events.TaskStateChanged, map[string]interface{}{
		"task_id": brokerTestTaskID, "step_transition_id": int64(77), "state": "COMPLETED",
	})
	require.Len(t, awaitDeliveries(t, external, 3), 3)
}

// TestStateChangeThenIndependentStateChangeNotifies keeps the move's own pair
// coalesced while allowing a second, independent state change in the same step.
func TestStateChangeThenIndependentStateChangeNotifies(t *testing.T) {
	external := newRecordingExternal()
	eventBus := newBrokerTestBus(t)
	startBroker(t, Options{Bus: eventBus, External: external})

	publishTaskEvent(t, eventBus, events.TaskStateChanged, map[string]interface{}{
		"task_id": brokerTestTaskID, "step_transition_id": int64(1), "state": "TODO",
	})
	publishTaskEvent(t, eventBus, events.TaskMoved, map[string]interface{}{
		"task_id": brokerTestTaskID, "step_transition_id": int64(1),
	})
	require.Len(t, awaitDeliveries(t, external, 1), 1)

	publishTaskEvent(t, eventBus, events.TaskStateChanged, map[string]interface{}{
		"task_id": brokerTestTaskID, "step_transition_id": int64(1), "state": "IN_PROGRESS",
	})
	require.Len(t, awaitDeliveries(t, external, 2), 2)
}

func TestAcceptanceA6FullQueueDropsWithoutBlockingPublisher(t *testing.T) {
	external := newBlockingExternal()
	eventBus := newBrokerTestBus(t)
	dropsBefore := counterValue(t, resourceDropTotal, "reason="+dropReasonQueueFull)
	startBroker(t, Options{Bus: eventBus, External: external, QueueSize: 1})

	publishTaskEvent(t, eventBus, events.TaskStateChanged, map[string]interface{}{"task_id": brokerTestTaskID})
	select {
	case <-external.started:
	case <-time.After(brokerTestWait):
		t.Fatal("worker never started delivering")
	}

	// The worker is held inside delivery, so the one-slot queue fills and the
	// rest are dropped. Publishing must stay prompt regardless.
	start := time.Now()
	for i := 0; i < 6; i++ {
		publishTaskEvent(t, eventBus, events.TaskStateChanged, map[string]interface{}{"task_id": brokerTestTaskID})
	}
	elapsed := time.Since(start)
	assert.Less(t, elapsed, 500*time.Millisecond, "a full queue must never block the event publisher")
	assert.Greater(t, counterValue(t, resourceDropTotal, "reason="+dropReasonQueueFull), dropsBefore,
		"drops must be counted")

	close(external.release)
}

// TestDeliveryDropsAreCounted covers the two delivery-boundary outcomes the
// design's drop metric declares: a full subscriber channel (reported by the
// transport) and a delivery call that never completed.
func TestDeliveryDropsAreCounted(t *testing.T) {
	external := newRecordingExternal()
	external.dropped = 2
	sessions := &recordingSessions{dropped: 1, failed: 1}
	eventBus := newBrokerTestBus(t)
	subscriberBefore := counterValue(t, resourceDropTotal, "reason="+dropReasonSubscriberFull)
	timeoutBefore := counterValue(t, resourceDropTotal, "reason="+dropReasonWorkerTimeout)
	startBroker(t, Options{Bus: eventBus, External: external, Sessions: sessions})

	publishTaskEvent(t, eventBus, events.TaskStateChanged, map[string]interface{}{"task_id": brokerTestTaskID})
	awaitSessionDeliveries(t, sessions, 1)

	assert.Equal(t, subscriberBefore+3, counterValue(t, resourceDropTotal, "reason="+dropReasonSubscriberFull),
		"two external and one session subscriber drops must be counted")
	assert.Equal(t, timeoutBefore+1, counterValue(t, resourceDropTotal, "reason="+dropReasonWorkerTimeout),
		"one failed delivery must be counted")
}

func counterValue(t *testing.T, counter *expvar.Map, key string) int64 {
	t.Helper()
	var value int64
	counter.Do(func(entry expvar.KeyValue) {
		if entry.Key != key {
			return
		}
		parsed, err := strconv.ParseInt(entry.Value.String(), 10, 64)
		if err == nil {
			value = parsed
		}
	})
	return value
}
