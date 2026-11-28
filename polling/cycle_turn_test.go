// Copyright 2026 The Zaparoo Project Contributors.
// SPDX-License-Identifier: Apache-2.0
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package polling

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	pn532 "github.com/ZaparooProject/go-pn532"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// startSessionInCallback starts a session that finds a tag and blocks in
// OnCardDetected until release is closed. It returns once the callback runs.
func startSessionInCallback(t *testing.T, release <-chan struct{}, callbackDone *atomic.Bool) *Session {
	t.Helper()
	device, transport := createMockDeviceWithTransport(t)
	transport.SetResponse(0x4A, []byte{
		0xD5, 0x4B, 0x01, 0x01, 0x00, 0x04, 0x00, 0x07, 0x04,
		0x12, 0x34, 0x56, 0x78, 0x9A, 0xBC,
	})
	transport.SetResponse(0x40, []byte{0x41, 0x00})
	session := NewSession(device, &Config{
		PollInterval:       5 * time.Millisecond,
		CardRemovalTimeout: time.Minute,
	})

	entered := make(chan struct{})
	var once atomic.Bool
	session.OnCardDetected = func(callbackCtx context.Context, _ *pn532.DetectedTag) error {
		if once.CompareAndSwap(false, true) {
			close(entered)
			// A failed test never closes release; cleanup cancels instead.
			select {
			case <-release:
			case <-callbackCtx.Done():
			}
			callbackDone.Store(true)
		}
		return nil
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = session.Start(ctx)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})

	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("OnCardDetected was not called")
	}
	return session
}

func TestSession_WriteToTagWaitsForCallbackInProgress(t *testing.T) {
	t.Parallel()

	release := make(chan struct{})
	var callbackDone atomic.Bool
	session := startSessionInCallback(t, release, &callbackDone)

	var wrote, overlapped atomic.Bool
	writeDone := make(chan error, 1)
	go func() {
		writeDone <- session.WriteToTag(context.Background(), context.Background(), createTestDetectedTag(),
			func(_ context.Context, _ pn532.Tag) error {
				overlapped.Store(!callbackDone.Load())
				wrote.Store(true)
				return nil
			})
	}()

	// The pause ack wait is 100 ms; give the write well past it to start.
	assert.Never(t, wrote.Load, 400*time.Millisecond, 10*time.Millisecond,
		"write ran while the polling cycle was still in its callback")
	close(release)

	select {
	case err := <-writeDone:
		require.NoError(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("write did not finish after the callback returned")
	}
	assert.True(t, wrote.Load())
	assert.False(t, overlapped.Load())
}

func TestSession_WriteToNextTagWaitsForCallbackInProgress(t *testing.T) {
	t.Parallel()

	release := make(chan struct{})
	var callbackDone atomic.Bool
	session := startSessionInCallback(t, release, &callbackDone)

	var wrote, overlapped atomic.Bool
	writeDone := make(chan error, 1)
	go func() {
		writeDone <- session.WriteToNextTag(context.Background(), context.Background(), 10*time.Second,
			func(_ context.Context, _ pn532.Tag) error {
				overlapped.Store(!callbackDone.Load())
				wrote.Store(true)
				return nil
			})
	}()

	assert.Never(t, wrote.Load, 400*time.Millisecond, 10*time.Millisecond,
		"write ran while the polling cycle was still in its callback")
	close(release)

	select {
	case err := <-writeDone:
		require.NoError(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("write did not finish after the callback returned")
	}
	assert.True(t, wrote.Load())
	assert.False(t, overlapped.Load())
}

func TestSession_WriteToNextTagTimesOutWaitingForCycle(t *testing.T) {
	t.Parallel()

	release := make(chan struct{})
	defer close(release)
	var callbackDone atomic.Bool
	session := startSessionInCallback(t, release, &callbackDone)

	err := session.WriteToNextTag(context.Background(), context.Background(), 200*time.Millisecond,
		func(_ context.Context, _ pn532.Tag) error {
			t.Error("write ran while the polling cycle was still in its callback")
			return nil
		})
	require.EqualError(t, err, "timeout waiting for tag")
}

func TestSession_PauseIgnoresStaleAck(t *testing.T) {
	t.Parallel()

	device, _ := createMockDeviceWithTransport(t)
	session := NewSession(device, nil)
	// An ack left over from an earlier pause nobody waited for.
	session.ackChan <- struct{}{}

	var acked atomic.Bool
	go func() {
		<-session.pauseChan
		time.Sleep(30 * time.Millisecond)
		acked.Store(true)
		session.ackChan <- struct{}{}
	}()

	require.NoError(t, session.pauseWithAck(context.Background()))
	assert.True(t, acked.Load(), "pause returned on the stale ack, before the loop acknowledged")
}

func TestSession_WriteToTagGivesUpWhileCycleRuns(t *testing.T) {
	t.Parallel()

	release := make(chan struct{})
	var callbackDone atomic.Bool
	session := startSessionInCallback(t, release, &callbackDone)
	defer close(release)
	write := func(_ context.Context, _ pn532.Tag) error {
		t.Error("write ran while the polling cycle was still in its callback")
		return nil
	}

	writeCtx, cancelWrite := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancelWrite()
	err := session.WriteToTag(context.Background(), writeCtx, createTestDetectedTag(), write)
	require.ErrorIs(t, err, context.DeadlineExceeded)

	sessionCtx, cancelSession := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancelSession()
	err = session.WriteToTag(sessionCtx, context.Background(), createTestDetectedTag(), write)
	require.ErrorContains(t, err, "failed to pause polling")
}

func TestSession_PollingStopsWhileWaitingForTurn(t *testing.T) {
	t.Parallel()

	device, _ := createMockDeviceWithTransport(t)
	session := NewSession(device, nil)
	session.cycleTurn <- struct{}{}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	cycle := func(context.Context) error {
		t.Error("cycle ran without the turn")
		return nil
	}

	require.ErrorIs(t, session.runPollingLoop(ctx, cycle), context.Canceled)
	require.ErrorIs(t, session.runCycle(ctx, cycle), context.Canceled)
}

func TestSession_CycleSkippedWhenPaused(t *testing.T) {
	t.Parallel()

	device, _ := createMockDeviceWithTransport(t)
	session := NewSession(device, nil)
	session.isPaused.Store(true)

	require.NoError(t, session.runCycle(context.Background(), func(context.Context) error {
		t.Error("cycle ran while paused")
		return nil
	}))
}
