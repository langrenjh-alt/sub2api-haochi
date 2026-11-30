package service

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type testGroupIPRotationStore struct {
	called chan struct{}
	calls  atomic.Int32
}

func (s *testGroupIPRotationStore) Rotate(ctx context.Context, batch int) (GroupIPRotationResult, error) {
	s.calls.Add(1)
	close(s.called)
	<-ctx.Done()
	return GroupIPRotationResult{}, ctx.Err()
}

func TestGroupIPRotationRunnerShutdown(t *testing.T) {
	store := &testGroupIPRotationStore{called: make(chan struct{})}
	runner := ProvideGroupIPRotationRunner(store)
	select {
	case <-store.called:
	case <-time.After(5 * time.Second):
		t.Fatal("runner did not start")
	}
	stopped := make(chan struct{})
	go func() { runner.Stop(); runner.Stop(); close(stopped) }()
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("shutdown did not cancel active rotation")
	}
	require.EqualValues(t, 1, store.calls.Load())
}

type testGroupIPRotationDrainStore struct {
	called chan int32
	calls  atomic.Int32
	fail   bool
}

func (s *testGroupIPRotationDrainStore) Rotate(_ context.Context, batch int) (GroupIPRotationResult, error) {
	call := s.calls.Add(1)
	s.called <- call
	if call == 1 {
		result := GroupIPRotationResult{Rotated: batch - 1, Skipped: 1}
		if s.fail {
			return result, errors.New("test batch failure")
		}
		return result, nil
	}
	return GroupIPRotationResult{}, nil
}

func TestGroupIPRotationRunnerDrainsFullBatchImmediately(t *testing.T) {
	store := &testGroupIPRotationDrainStore{called: make(chan int32, 8)}
	runner := ProvideGroupIPRotationRunner(store)
	defer runner.Stop()
	for expected := int32(1); expected <= 2; expected++ {
		select {
		case call := <-store.called:
			require.Equal(t, expected, call)
		case <-time.After(time.Second):
			t.Fatal("full batch did not immediately drain into the next batch")
		}
	}
	select {
	case <-store.called:
		t.Fatal("partial batch must wait for the next poll")
	case <-time.After(150 * time.Millisecond):
	}
	require.EqualValues(t, 2, store.calls.Load())
}

func TestGroupIPRotationRunnerBacksOffFullBatchError(t *testing.T) {
	store := &testGroupIPRotationDrainStore{called: make(chan int32, 8), fail: true}
	runner := ProvideGroupIPRotationRunner(store)
	defer runner.Stop()
	select {
	case <-store.called:
	case <-time.After(time.Second):
		t.Fatal("runner did not start")
	}
	select {
	case <-store.called:
		t.Fatal("failed full batch must back off instead of busy-looping")
	case <-time.After(150 * time.Millisecond):
	}
	require.EqualValues(t, 1, store.calls.Load())
}
