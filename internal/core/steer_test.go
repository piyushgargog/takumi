package core

import (
	"testing"

	"takumi/internal/tools"
)

func TestSteer(t *testing.T) {
	a := NewAgent(nil, tools.NewRegistry(), &tools.Context{}, "", 5)
	a.Steer("hello")
	a.Steer("world")
	msgs := a.drainSteer()
	if len(msgs) != 2 || msgs[0].Content != "hello" || msgs[1].Content != "world" {
		t.Errorf("got %v", msgs)
	}
	if len(a.drainSteer()) != 0 {
		t.Error("drain should empty")
	}
}

func TestSteerNonBlocking(t *testing.T) {
	a := NewAgent(nil, tools.NewRegistry(), &tools.Context{}, "", 5)
	for i := 0; i < 100; i++ {
		a.Steer("x") // must not block when full
	}
}
