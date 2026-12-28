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

package pn532

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// sleepyCard is a reader with one NTAG that can miss a command. As on real
// hardware, the card then ignores everything until InListPassiveTarget selects
// it again, and InSelect reports success without waking it.
type sleepyCard struct {
	*MockTransport
	onFind     func() error
	uid        []byte
	retries    [][]byte
	loseBefore int
	reads      int
	finds      int
	releases   int
	asleep     bool
	gone       bool
}

func newSleepyCard(t *testing.T, loseBefore int) (*Device, *sleepyCard) {
	t.Helper()
	mock := NewMockTransport()
	t.Cleanup(func() { _ = mock.Close() })
	card := &sleepyCard{
		MockTransport: mock, loseBefore: loseBefore,
		uid: []byte{0x04, 0x80, 0x7B, 0x0A, 0xC0, 0x1C, 0x91},
	}
	device, err := New(card)
	require.NoError(t, err)
	return device, card
}

func (c *sleepyCard) SendCommand(ctx context.Context, cmd byte, args []byte) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	switch cmd {
	case cmdRFConfiguration:
		if args[0] == 0x05 {
			c.retries = append(c.retries, append([]byte(nil), args[1:]...))
		}
		return []byte{0x33}, nil
	case cmdInSelect:
		return []byte{0x55, 0x00}, nil
	case cmdInRelease:
		c.releases++
		return []byte{0x53, 0x00}, nil
	case cmdInListPassiveTarget:
		return c.find()
	case cmdInDataExchange:
		c.reads++
		if c.reads == c.loseBefore {
			c.asleep = true
		}
		if c.asleep || c.gone {
			return []byte{0x41, 0x01}, nil
		}
		return append([]byte{0x41, 0x00}, make([]byte, 16)...), nil
	default:
		return nil, errors.New("unexpected command")
	}
}

func (c *sleepyCard) find() ([]byte, error) {
	c.finds++
	if c.onFind != nil {
		if err := c.onFind(); err != nil {
			return nil, err
		}
	}
	if c.gone {
		return []byte{0x4B, 0x00}, nil
	}
	c.asleep = false
	return append([]byte{0x4B, 0x01, 0x01, 0x00, 0x44, 0x00, 0x07}, c.uid...), nil
}

func TestNTAG_ReadBlock_WakesCardBeforeRetry(t *testing.T) {
	t.Parallel()

	device, card := newSleepyCard(t, 1)
	require.NoError(t, device.SetPollingRetries(context.Background(), 0x20))

	data, err := NewNTAGTag(device, card.uid, 0).ReadBlock(context.Background(), 4)

	require.NoError(t, err)
	assert.Len(t, data, 4)
	assert.Equal(t, 2, card.reads, "one failed read, one good one")
	assert.Equal(t, 1, card.finds)
	assert.Equal(t, [][]byte{{0x20, 0x01, 0xFF}, {0x20, 0x01, wakeActivationRetries}, {0x20, 0x01, 0xFF}},
		card.retries, "the session's retry configuration is put back")
}

func TestNTAG_ReadBlock_DoesNotReadAMissingCard(t *testing.T) {
	t.Parallel()

	device, card := newSleepyCard(t, 1)
	card.gone = true

	_, err := NewNTAGTag(device, card.uid, 0).ReadBlock(context.Background(), 4)

	require.ErrorIs(t, err, ErrTagReadFailed)
	assert.True(t, isRetryableRFError(err), "the read's own error is reported")
	assert.Equal(t, 1, card.reads, "retries look for the card instead of reading")
	assert.Equal(t, 2, card.finds)
}

func TestNTAG_ReadBlock_GoodReadDoesNotReselect(t *testing.T) {
	t.Parallel()

	device, card := newSleepyCard(t, 0)
	_, err := NewNTAGTag(device, card.uid, 0).ReadBlock(context.Background(), 4)
	require.NoError(t, err)
	assert.Zero(t, card.finds)
}

func TestDevice_WakeTarget(t *testing.T) {
	t.Parallel()

	device, card := newSleepyCard(t, 0)
	require.NoError(t, device.WakeTarget(context.Background(), card.uid))
	assert.Equal(t, []byte{0xFF, 0x01, 0xFF}, card.retries[len(card.retries)-1], "the chip's own configuration")
	require.ErrorIs(t, device.WakeTarget(context.Background(), []byte{4, 1, 2, 3, 4, 5, 6}), errWakeOtherTag)
	assert.Equal(t, 1, card.releases, "the other card is let go, so no write can reach it")
	card.gone = true
	require.ErrorIs(t, device.WakeTarget(context.Background(), card.uid), errWakeNoTag)
}

func TestDevice_RedetectTag_RestoresRetriesAfterCancel(t *testing.T) {
	t.Parallel()

	device, card := newSleepyCard(t, 0)
	ctx, cancel := context.WithCancel(context.Background())
	card.onFind = func() error {
		cancel()
		return ctx.Err()
	}

	_, err := device.RedetectTag(ctx)

	require.ErrorIs(t, err, context.Canceled)
	assert.Equal(t, []byte{0xFF, 0x01, 0xFF}, card.retries[len(card.retries)-1])
}
