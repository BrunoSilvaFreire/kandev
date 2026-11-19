// Package resourcebroker turns task-state events into MCP
// notifications/resources/updated pushes.
//
// The event bus is synchronous: a handler that does I/O inline would delay the
// task move (or state change) that published the event. The broker therefore
// does no I/O on the bus goroutine. It maps an event to the changed task and
// enqueues that change into a small bounded queue. A single worker drains the
// queue and delivers through the two surfaces:
//
//   - the backend's in-process external MCP server (NotifyResource), and
//   - every live agentctl host for the task (in-session MCP).
//
// A move publishes task.state_changed (when the state changed) and task.moved
// with the same stable step-transition identity. The worker coalesces them by
// that identity — not by a wall-clock window — so a delayed pair still yields
// exactly one notification, while a state-preserving move followed by a real
// state change still notifies once for each change (see coalescer).
//
// A full queue drops the newest event and counts it. Losing one update is
// recoverable — the client can resources/read the task — while blocking a task
// move is not.
package resourcebroker

import (
	"context"
	"encoding/json"
	"math"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kandev/kandev/internal/common/logger"
	"github.com/kandev/kandev/internal/events"
	"github.com/kandev/kandev/internal/events/bus"
	"go.uber.org/zap"
)

const (
	// DefaultQueueSize bounds pending changed-task entries.
	DefaultQueueSize = 1024
	// deliveryTimeout bounds one session fan-out so a wedged agentctl HTTP call
	// cannot hold the worker forever.
	deliveryTimeout       = 2 * time.Second
	taskResourceURIPrefix = "tasks://"

	// Delivery surface labels are a closed set.
	surfaceExternal = "external"
	surfaceSession  = "session"

	// Drop reason labels are a closed set.
	dropReasonQueueFull      = "queue_full"
	dropReasonSubscriberFull = "subscriber_full"
	dropReasonWorkerTimeout  = "worker_timeout"

	// Change kinds. Only the two a move publishes participate in coalescing.
	changeKindState         = "state_changed"
	changeKindMoved         = "moved"
	changeKindClarification = "clarification"
)

// ExternalNotifier delivers one resource update to the external MCP endpoint's
// subscribed sessions. It reports how many subscribed sessions accepted the
// notification and how many were dropped (a full or closed session channel).
type ExternalNotifier interface {
	NotifyResource(uri string) (delivered, dropped int)
}

// SessionNotifier delivers one resource update to every live in-session MCP
// host of a task. delivered counts sessions that accepted it; dropped counts
// subscribed sessions whose channel was full; failed counts delivery calls that
// did not complete (timeout or transport error).
type SessionNotifier interface {
	NotifyMCPResourceForTask(ctx context.Context, taskID, uri string) (delivered, dropped, failed int)
}

// Options configures the broker. Bus is required; either notifier may be nil
// (for a host that only exposes one surface).
type Options struct {
	Bus      bus.EventBus
	External ExternalNotifier
	Sessions SessionNotifier
	Logger   *logger.Logger
	// QueueSize bounds pending changed-task entries.
	QueueSize int
	// ClarificationTaskID maps a message.added payload to the task whose new
	// pending question should notify subscribers. Nil disables the
	// clarification trigger; the predicate itself stays wherever its other
	// consumers live so the two cannot drift.
	ClarificationTaskID func(data map[string]interface{}) (taskID string, ok bool)
}

// taskChange is one queued state change for one task.
type taskChange struct {
	taskID string
	// transitionID is the task's step-transition identity at publication time.
	// It is the stable key that makes one move's event pair coalesce.
	transitionID string
	kind         string
}

// Broker is the task-event → resource-notification bridge.
type Broker struct {
	opts Options

	mu      sync.Mutex
	running bool
	queue   chan taskChange
	cancel  context.CancelFunc
	subs    []bus.Subscription
	wg      sync.WaitGroup
}

// New builds a broker. Call Start to subscribe and spawn the worker.
func New(opts Options) *Broker {
	if opts.QueueSize <= 0 {
		opts.QueueSize = DefaultQueueSize
	}
	if opts.Logger == nil {
		opts.Logger = logger.Default()
	}
	return &Broker{opts: opts}
}

// TaskURI returns the canonical task-resource URI for one task.
func TaskURI(taskID string) string {
	return taskResourceURIPrefix + taskID
}

// Start subscribes to the task-state events and starts the delivery worker.
// It is a no-op when the broker is already running or has no event bus.
func (b *Broker) Start(ctx context.Context) error {
	if b == nil || b.opts.Bus == nil {
		return nil
	}
	b.mu.Lock()
	if b.running {
		b.mu.Unlock()
		return nil
	}
	// The worker outlives the caller's startup context; Stop cancels it.
	runCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	b.cancel = cancel
	b.queue = make(chan taskChange, b.opts.QueueSize)
	b.running = true
	b.mu.Unlock()

	b.wg.Add(1)
	go b.run(runCtx)

	type subscription struct {
		subject string
		handler bus.EventHandler
	}
	subjects := []subscription{
		{events.TaskStateChanged, b.handleTaskEvent},
		{events.TaskMoved, b.handleTaskEvent},
	}
	if b.opts.ClarificationTaskID != nil {
		subjects = append(subjects, subscription{events.MessageAdded, b.handleClarificationEvent})
	}
	subs := make([]bus.Subscription, 0, len(subjects))
	for _, entry := range subjects {
		sub, err := b.opts.Bus.Subscribe(entry.subject, entry.handler)
		if err != nil {
			for _, existing := range subs {
				_ = existing.Unsubscribe()
			}
			b.stopWorker()
			return err
		}
		subs = append(subs, sub)
	}
	b.mu.Lock()
	b.subs = subs
	b.mu.Unlock()
	return nil
}

// Stop unsubscribes, cancels the worker, and waits for it to drain.
func (b *Broker) Stop() {
	if b == nil {
		return
	}
	b.mu.Lock()
	subs := b.subs
	b.subs = nil
	b.mu.Unlock()
	for _, sub := range subs {
		_ = sub.Unsubscribe()
	}
	b.stopWorker()
}

// stopWorker cancels and joins the worker.
func (b *Broker) stopWorker() {
	b.mu.Lock()
	cancel := b.cancel
	b.cancel = nil
	b.running = false
	b.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	b.wg.Wait()
}

// handleTaskEvent enqueues a changed task without doing any I/O.
func (b *Broker) handleTaskEvent(_ context.Context, event *bus.Event) error {
	change, ok := b.taskChangeFromEvent(event)
	if ok {
		b.enqueue(change)
	}
	return nil
}

// handleClarificationEvent enqueues the task whose pending question changed.
func (b *Broker) handleClarificationEvent(_ context.Context, event *bus.Event) error {
	data, ok := eventData(event)
	if !ok {
		return nil
	}
	taskID, eligible := b.opts.ClarificationTaskID(data)
	if !eligible {
		return nil
	}
	b.enqueue(taskChange{taskID: taskID, kind: changeKindClarification})
	return nil
}

// taskChangeFromEvent maps one task event onto a queued change.
func (b *Broker) taskChangeFromEvent(event *bus.Event) (taskChange, bool) {
	data, ok := eventData(event)
	if !ok {
		return taskChange{}, false
	}
	taskID, _ := data["task_id"].(string)
	if taskID == "" {
		return taskChange{}, false
	}
	transitionID := transitionIdentity(data)
	kind := changeKindState
	if event.Type == events.TaskMoved {
		kind = changeKindMoved
	}
	return taskChange{taskID: taskID, transitionID: transitionID, kind: kind}, true
}

// enqueue never blocks. A full queue drops the newest change and counts it.
func (b *Broker) enqueue(change taskChange) {
	if change.taskID == "" {
		return
	}
	b.mu.Lock()
	running := b.running
	queue := b.queue
	b.mu.Unlock()
	if !running || queue == nil {
		return
	}
	select {
	case queue <- change:
	default:
		recordDrop(dropReasonQueueFull, 1)
		b.opts.Logger.Debug("MCP resource notification dropped",
			zap.String("reason", dropReasonQueueFull), zap.String("task_id", change.taskID))
	}
}

// run drains the queue and delivers one notification per real task change.
func (b *Broker) run(ctx context.Context) {
	defer b.wg.Done()
	coalescer := newCoalescer()
	for {
		change, ok := b.nextChange(ctx)
		if !ok {
			return
		}
		if coalescer.shouldSuppress(change) {
			continue
		}
		b.deliver(ctx, TaskURI(change.taskID), change.taskID)
	}
}

// nextChange blocks until one change is available or the broker stops.
func (b *Broker) nextChange(ctx context.Context) (taskChange, bool) {
	select {
	case change := <-b.queue:
		return change, true
	case <-ctx.Done():
		return taskChange{}, false
	}
}

// deliver sends one URI to the external endpoint and to every in-session host
// for the task, recording what happened at the delivery boundary.
func (b *Broker) deliver(ctx context.Context, uri, taskID string) {
	if b.opts.External != nil {
		_, dropped := b.opts.External.NotifyResource(uri)
		recordNotify(surfaceExternal)
		recordDrop(dropReasonSubscriberFull, dropped)
	}
	if b.opts.Sessions == nil || taskID == "" {
		return
	}
	deliveryCtx, cancel := context.WithTimeout(ctx, deliveryTimeout)
	defer cancel()
	// failed counts delivery calls that never completed (a cancelled delivery
	// budget or a transport error), which is the design's worker_timeout.
	_, dropped, failed := b.opts.Sessions.NotifyMCPResourceForTask(deliveryCtx, taskID, uri)
	recordNotify(surfaceSession)
	recordDrop(dropReasonSubscriberFull, dropped)
	recordDrop(dropReasonWorkerTimeout, failed)
}

// transitionIdentity normalizes a task event's step-transition identifier.
//
// The producer publishes models.Task.WorkflowStepTransitionID, an int64 ledger
// row identifier, on both task.state_changed and task.moved. A bus that
// JSON round-trips events (NATS) delivers it as a float64, and tests or older
// producers may hand the broker a string. Zero or absent means the event belongs
// to no step transition, so there is no move identity to coalesce on.
func transitionIdentity(data map[string]interface{}) string {
	switch typed := data["step_transition_id"].(type) {
	case int64:
		return transitionIDString(typed)
	case int:
		return transitionIDString(int64(typed))
	case int32:
		return transitionIDString(int64(typed))
	case uint64:
		if typed == 0 {
			return ""
		}
		return strconv.FormatUint(typed, 10)
	case float64:
		if typed != math.Trunc(typed) {
			return ""
		}
		return transitionIDString(int64(typed))
	case json.Number:
		identifier, err := typed.Int64()
		if err != nil {
			return ""
		}
		return transitionIDString(identifier)
	case string:
		return strings.TrimSpace(typed)
	default:
		return ""
	}
}

func transitionIDString(identifier int64) string {
	if identifier == 0 {
		return ""
	}
	return strconv.FormatInt(identifier, 10)
}

func eventData(event *bus.Event) (map[string]interface{}, bool) {
	if event == nil {
		return nil, false
	}
	data, ok := event.Data.(map[string]interface{})
	return data, ok
}
