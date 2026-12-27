package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/kandev/kandev/internal/events"
	"github.com/kandev/kandev/internal/events/bus"
)

type capturedDocumentEvent struct {
	event *bus.Event
	ctx   context.Context
}

func subscribeDocumentEvents(t *testing.T, eventBus *bus.MemoryEventBus) <-chan capturedDocumentEvent {
	t.Helper()
	ch := make(chan capturedDocumentEvent, 16)
	if _, err := eventBus.Subscribe(events.TaskDocumentChanged, func(ctx context.Context, event *bus.Event) error {
		ch <- capturedDocumentEvent{event: event, ctx: ctx}
		return nil
	}); err != nil {
		t.Fatalf("subscribe document events: %v", err)
	}
	return ch
}

func assertDocumentEvent(t *testing.T, ch <-chan capturedDocumentEvent, taskID, key string) {
	t.Helper()
	select {
	case captured := <-ch:
		if captured.event.Type != events.TaskDocumentChanged {
			t.Fatalf("event type = %q, want %q", captured.event.Type, events.TaskDocumentChanged)
		}
		if captured.event.Source != "document-service" {
			t.Fatalf("event source = %q, want document-service", captured.event.Source)
		}
		payload, ok := captured.event.Data.(map[string]interface{})
		if !ok {
			t.Fatalf("event data = %#v, want map", captured.event.Data)
		}
		if len(payload) != 2 || payload["task_id"] != taskID || payload["document_key"] != key {
			t.Fatalf("event payload = %#v, want only task_id/document_key", payload)
		}
		if _, hasDeadline := captured.ctx.Deadline(); !hasDeadline {
			t.Fatal("publish context has no bounded deadline")
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("no %s event for %s/%s", events.TaskDocumentChanged, taskID, key)
	}
}

func assertNoDocumentEvent(t *testing.T, ch <-chan capturedDocumentEvent) {
	t.Helper()
	select {
	case captured := <-ch:
		t.Fatalf("unexpected document event: %#v", captured.event)
	default:
	}
}

func TestDocumentServicePublishesAfterCommittedMutations(t *testing.T) {
	svc, repo := newDocumentTestService(t)
	ctx := context.Background()
	eventBus := bus.NewMemoryEventBus(accessTestLogger(t))
	t.Cleanup(eventBus.Close)
	ch := subscribeDocumentEvents(t, eventBus)
	svc.SetEventBus(eventBus)

	doc, err := svc.CreateOrUpdateDocument(ctx, "task-doc", "technical-design", "custom", "Technical design", "body", "agent", "Agent")
	if err != nil {
		t.Fatalf("create document: %v", err)
	}
	assertDocumentEvent(t, ch, "task-doc", "technical-design")
	if stored, err := repo.GetDocument(ctx, "task-doc", "technical-design"); err != nil || stored == nil {
		t.Fatalf("document not committed before event: %v", err)
	}

	// Coalesced save emits again.
	if _, err := svc.CreateOrUpdateDocument(ctx, "task-doc", "technical-design", "custom", "Technical design", "body 2", "agent", "Agent"); err != nil {
		t.Fatalf("coalesced save: %v", err)
	}
	assertDocumentEvent(t, ch, "task-doc", "technical-design")

	rev, err := svc.RevertDocument(ctx, "task-doc", "technical-design", doc.ID)
	if err != nil {
		// doc.ID is the head id; use the latest revision id for revert.
		latest, latestErr := svc.GetLatestDocumentRevision(ctx, "task-doc", "technical-design")
		if latestErr != nil || latest == nil {
			t.Fatalf("latest revision: %v", latestErr)
		}
		rev, err = svc.RevertDocument(ctx, "task-doc", "technical-design", latest.ID)
	}
	if err != nil {
		t.Fatalf("revert document: %v", err)
	}
	_ = rev
	assertDocumentEvent(t, ch, "task-doc", "technical-design")

	base := t.TempDir()
	if _, err := svc.UploadAttachment(ctx, "task-doc", "diagram", "diagram.png", "image/png", []byte("png"), base); err != nil {
		t.Fatalf("upload attachment: %v", err)
	}
	assertDocumentEvent(t, ch, "task-doc", "diagram")

	if err := svc.DeleteDocument(ctx, "task-doc", "technical-design"); err != nil {
		t.Fatalf("delete document: %v", err)
	}
	assertDocumentEvent(t, ch, "task-doc", "technical-design")
	if stored, err := repo.GetDocument(ctx, "task-doc", "technical-design"); err == nil && stored != nil {
		t.Fatal("document still present after delete event")
	}

	// Missing delete emits nothing.
	if err := svc.DeleteDocument(ctx, "task-doc", "technical-design"); !errors.Is(err, ErrDocumentNotFound) {
		t.Fatalf("second delete error = %v, want ErrDocumentNotFound", err)
	}
	assertNoDocumentEvent(t, ch)
}

func TestDocumentServicePublishesNothingForFailedMutations(t *testing.T) {
	svc, repo := newDocumentTestService(t)
	ctx := context.Background()
	eventBus := bus.NewMemoryEventBus(accessTestLogger(t))
	t.Cleanup(eventBus.Close)
	ch := subscribeDocumentEvents(t, eventBus)
	stub := &stubDocRepo{docRepo: repo, writeErr: errors.New("write failed")}
	svc.repo = stub
	svc.SetEventBus(eventBus)

	if _, err := svc.CreateOrUpdateDocument(ctx, "task-doc", "technical-design", "custom", "Technical design", "body", "agent", "Agent"); err == nil {
		t.Fatal("create error = nil, want write failure")
	}
	assertNoDocumentEvent(t, ch)

	stub.writeErr = nil
	stub.deleteErr = errors.New("delete failed")
	if _, err := svc.CreateOrUpdateDocument(ctx, "task-doc", "technical-design", "custom", "Technical design", "body", "agent", "Agent"); err != nil {
		t.Fatalf("create document: %v", err)
	}
	assertDocumentEvent(t, ch, "task-doc", "technical-design")
	if err := svc.DeleteDocument(ctx, "task-doc", "technical-design"); err == nil {
		t.Fatal("delete error = nil, want delete failure")
	}
	assertNoDocumentEvent(t, ch)

	stub.deleteErr = nil
	stub.createErr = errors.New("attachment create failed")
	if _, err := svc.UploadAttachment(ctx, "task-doc", "diagram", "diagram.png", "image/png", []byte("png"), t.TempDir()); err == nil {
		t.Fatal("upload error = nil, want create failure")
	}
	assertNoDocumentEvent(t, ch)
}

type failingDocumentEventBus struct {
	bus.EventBus
}

func (failingDocumentEventBus) Publish(context.Context, string, *bus.Event) error {
	return errors.New("bus unavailable")
}

func TestDocumentServicePreservesMutationWhenEventPublishFails(t *testing.T) {
	svc, _ := newDocumentTestService(t)
	ctx := context.Background()
	svc.SetEventBus(failingDocumentEventBus{})
	if _, err := svc.CreateOrUpdateDocument(ctx, "task-doc", "technical-design", "custom", "Technical design", "body", "agent", "Agent"); err != nil {
		t.Fatalf("create document with failing bus: %v", err)
	}
	doc, err := svc.GetDocument(ctx, "task-doc", "technical-design")
	if err != nil || doc == nil {
		t.Fatalf("committed document unreadable after bus failure: %v", err)
	}
}
