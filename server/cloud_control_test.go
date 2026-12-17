//go:build integration

package server

import (
	"context"
	"testing"
	"time"

	"neochat/conversation"
	"neochat/internal/dbtest"
)

func TestCloudControlsAcrossInstances(t *testing.T) {
	a, b := CloudControl{dbtest.Redis(t)}, CloudControl{dbtest.Redis(t)}
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	id := conversation.NewID()
	if !a.wait(ctx, "owner", id, func() {
		if b.answer(ctx, "other", id, true) {
			t.Error("wrong user accepted")
		}
		if !b.answer(ctx, "owner", id, true) {
			t.Error("valid decision rejected")
		}
		if b.answer(ctx, "owner", id, false) {
			t.Error("approval overwritten")
		}
	}) {
		t.Fatal("remote approval not received")
	}
	stopped, stop := context.WithCancel(ctx)
	defer stop()
	job := &streamJob{id: id, userID: "owner", cancel: stop}
	go a.watchStop(stopped, job)
	if err := b.Redis.Set(ctx, stopKeys("owner", id, "")[0], "1", time.Minute).Err(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-stopped.Done():
		if stopped.Err() != context.Canceled {
			t.Fatal("stop timeout")
		}
	case <-ctx.Done():
		t.Fatal("stop not received")
	}
}
