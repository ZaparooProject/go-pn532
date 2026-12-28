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

// gainTransport records the analog settings sent through RFConfiguration.
type gainTransport struct {
	*MockTransport
	analog [][]byte
}

func (g *gainTransport) SendCommand(ctx context.Context, cmd byte, args []byte) ([]byte, error) {
	if cmd == cmdRFConfiguration && len(args) > 0 && args[0] == 0x0A {
		g.analog = append(g.analog, append([]byte(nil), args...))
	}
	return g.MockTransport.SendCommand(ctx, cmd, args)
}

func newGainDevice(t *testing.T) (*Device, *gainTransport) {
	t.Helper()
	mock := NewMockTransport()
	t.Cleanup(func() { _ = mock.Close() })
	mock.SetResponse(0x02, []byte{0x03, 0x32, 0x01, 0x06, 0x07}) // GetFirmwareVersion
	mock.SetResponse(0x14, []byte{0x15})                         // SAMConfiguration
	mock.SetResponse(0x32, []byte{0x33})                         // RFConfiguration
	transport := &gainTransport{MockTransport: mock}
	device, err := New(transport)
	require.NoError(t, err)
	return device, transport
}

func TestDevice_SetReceiverGain(t *testing.T) {
	t.Parallel()

	for gain, rfCfg := range map[int]byte{18: 0x29, 23: 0x39, 33: 0x49, DefaultReceiverGain: 0x59, 43: 0x69, 48: 0x79} {
		device, transport := newGainDevice(t)

		require.NoError(t, device.SetReceiverGain(context.Background(), gain))

		require.Len(t, transport.analog, 1)
		assert.Equal(t,
			[]byte{0x0A, rfCfg, 0xF4, 0x3F, 0x11, 0x4D, 0x85, 0x61, 0x6F, 0x26, 0x62, 0x87},
			transport.analog[0], "gain %d dB", gain)
	}
	assert.Len(t, ReceiverGains(), 6)
}

func TestDevice_SetReceiverGain_Invalid(t *testing.T) {
	t.Parallel()

	device, transport := newGainDevice(t)
	require.ErrorIs(t, device.SetReceiverGain(context.Background(), 30), ErrInvalidParameter)
	assert.Empty(t, transport.analog)
}

func TestDevice_ReceiverGainSurvivesReinitialization(t *testing.T) {
	t.Parallel()

	device, transport := newGainDevice(t)
	require.NoError(t, device.Init(context.Background()))
	assert.Empty(t, transport.analog, "the chip's own gain is left alone")

	require.NoError(t, device.SetReceiverGain(context.Background(), 33))
	require.NoError(t, device.Reset(context.Background()))
	require.NoError(t, device.HardReset(context.Background()))

	require.Len(t, transport.analog, 3)
	assert.Equal(t, transport.analog[0], transport.analog[1])
	assert.Equal(t, transport.analog[0], transport.analog[2])
}

func TestDevice_ReceiverGainIsNotKeptWhenItFails(t *testing.T) {
	t.Parallel()

	device, transport := newGainDevice(t)
	transport.SetError(0x32, errors.New("bus error"))
	require.Error(t, device.SetReceiverGain(context.Background(), 33))
	transport.ClearError(0x32)
	transport.analog = nil

	require.NoError(t, device.Init(context.Background()))
	assert.Empty(t, transport.analog)
}
