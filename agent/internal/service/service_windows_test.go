//go:build windows

package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
)

type testWindowsService struct {
	states    []svc.State
	lastState svc.State
	stops     int
	control   func() (svc.Status, error)
}

func (s *testWindowsService) Query() (svc.Status, error) {
	s.lastState = s.states[0]
	if len(s.states) > 1 {
		s.states = s.states[1:]
	}
	return svc.Status{State: s.lastState}, nil
}

func (s *testWindowsService) Control(cmd svc.Cmd) (svc.Status, error) {
	if cmd != svc.Stop {
		return svc.Status{}, errors.New("unexpected service command")
	}
	s.stops++
	if s.control != nil {
		return s.control()
	}
	return svc.Status{State: svc.StopPending}, nil
}

func TestStopWindowsServiceWaitsForStoppedState(t *testing.T) {
	for _, tt := range []struct {
		name  string
		state []svc.State
		stops int
	}{
		{"running", []svc.State{svc.Running, svc.StopPending, svc.Stopped}, 1},
		{"stopping", []svc.State{svc.StopPending, svc.StopPending, svc.Stopped}, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := &testWindowsService{states: tt.state}
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			if err := stopWindowsService(ctx, s, time.Millisecond); err != nil {
				t.Fatal(err)
			}
			if s.lastState != svc.Stopped || s.stops != tt.stops {
				t.Fatalf("last observed state = %v, stop commands = %d, want stopped after %d stop commands", s.lastState, s.stops, tt.stops)
			}
		})
	}
}

func TestStopWindowsServiceTimesOutWhileStopIsPending(t *testing.T) {
	s := &testWindowsService{states: []svc.State{svc.StopPending}}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if err := stopWindowsService(ctx, s, time.Second); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("error = %v, want deadline exceeded", err)
	}
}

func TestWaitForWindowsStopReturnsWhileControlIsBlocked(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	started := make(chan struct{})
	s := &testWindowsService{states: []svc.State{svc.Running}}
	s.control = func() (svc.Status, error) {
		close(started)
		<-release
		return svc.Status{State: svc.StopPending}, nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	result := make(chan error, 1)
	go func() {
		result <- waitForWindowsStop(ctx, func() error {
			return stopWindowsService(ctx, s, time.Second)
		})
	}()
	select {
	case <-started:
		cancel()
	case <-time.After(time.Second):
		t.Fatal("stop command did not start")
	}
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("error = %v, want context canceled", err)
		}
	case <-time.After(time.Second):
		t.Fatal("stop still waiting for a blocked SCM call after cancellation")
	}
}

func TestStopWindowsServiceRechecksStateAfterStopIsRejected(t *testing.T) {
	for _, state := range []svc.State{svc.Stopped, svc.StartPending} {
		t.Run(windowsStatusText(state), func(t *testing.T) {
			s := &testWindowsService{states: []svc.State{svc.Running, state, svc.Stopped}}
			s.control = func() (svc.Status, error) {
				return svc.Status{State: state}, windows.ERROR_SERVICE_CANNOT_ACCEPT_CTRL
			}
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			if err := stopWindowsService(ctx, s, time.Millisecond); err != nil || s.lastState != svc.Stopped {
				t.Fatalf("error = %v, last observed state = %v, want stopped", err, s.lastState)
			}
		})
	}
}
