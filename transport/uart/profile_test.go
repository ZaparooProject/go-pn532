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

//go:build !darwin || cgo

//nolint:paralleltest // Tests replace package-level serial enumeration/open functions.
package uart

import (
	"bytes"
	"context"
	"errors"
	"testing"

	pn532 "github.com/ZaparooProject/go-pn532"
	virt "github.com/ZaparooProject/go-pn532/internal/testing"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.bug.st/serial"
	"go.bug.st/serial/enumerator"
)

func TestResolveDeviceProfile(t *testing.T) {
	original := getDetailedPortsList
	t.Cleanup(func() { getDetailedPortsList = original })

	tests := []struct {
		port    *enumerator.PortDetails
		listErr error
		name    string
		want    deviceProfile
	}{
		{
			name: "exact PN532Killer metadata",
			port: &enumerator.PortDetails{
				Name: "/dev/ttyACM0", VID: "1a86", PID: "55d3", Product: "PN532Killer-UART",
			},
			want: profilePN532Killer,
		},
		{
			name: "missing product",
			port: &enumerator.PortDetails{Name: "/dev/ttyACM0", VID: "1A86", PID: "55D3"},
			want: profileGeneric,
		},
		{
			name: "wrong product",
			port: &enumerator.PortDetails{
				Name: "/dev/ttyACM0", VID: "1A86", PID: "55D3", Product: "USB Serial",
			},
			want: profileGeneric,
		},
		{
			name: "wrong VID PID",
			port: &enumerator.PortDetails{
				Name: "/dev/ttyACM0", VID: "1A86", PID: "7523", Product: "PN532Killer-UART",
			},
			want: profileGeneric,
		},
		{
			name:    "enumeration failure",
			listErr: errors.New("enumeration failed"),
			want:    profileGeneric,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			getDetailedPortsList = func() ([]*enumerator.PortDetails, error) {
				if tt.port == nil {
					return nil, tt.listErr
				}
				return []*enumerator.PortDetails{tt.port}, tt.listErr
			}

			assert.Equal(t, tt.want, resolveDeviceProfile("/dev/ttyACM0"))
		})
	}
}

func TestSerialModeProfileSettings(t *testing.T) {
	genericMode := serialMode(profileGeneric)
	assert.Nil(t, genericMode.InitialStatusBits)

	killerMode := serialMode(profilePN532Killer)
	require.NotNil(t, killerMode.InitialStatusBits)
	assert.False(t, killerMode.InitialStatusBits.DTR)
	assert.False(t, killerMode.InitialStatusBits.RTS)
}

func TestPN532KillerProfilePersistsAcrossReconnect(t *testing.T) {
	originalEnumerate := getDetailedPortsList
	originalOpen := openSerialPort
	t.Cleanup(func() {
		getDetailedPortsList = originalEnumerate
		openSerialPort = originalOpen
	})

	getDetailedPortsList = func() ([]*enumerator.PortDetails, error) {
		return []*enumerator.PortDetails{{
			Name: "/dev/ttyACM0", VID: "1A86", PID: "55D3", Product: "PN532Killer-UART",
		}}, nil
	}

	var modes []*serial.Mode
	openSerialPort = func(_ string, mode *serial.Mode) (serial.Port, error) {
		modes = append(modes, mode)
		return NewMockSerialPort(virt.NewVirtualPN532()), nil
	}

	transport, err := New("/dev/ttyACM0")
	require.NoError(t, err)
	require.NoError(t, transport.Reconnect())
	require.Len(t, modes, 2)
	for _, mode := range modes {
		require.NotNil(t, mode.InitialStatusBits)
		assert.False(t, mode.InitialStatusBits.DTR)
		assert.False(t, mode.InitialStatusBits.RTS)
	}
	assert.True(t, transport.HasCapability(pn532.CapabilityRequiresRawType2Commands))
}

type recordingSerialPort struct {
	serial.Port
	writes [][]byte
}

func (p *recordingSerialPort) Write(data []byte) (int, error) {
	p.writes = append(p.writes, append([]byte(nil), data...))
	return p.Port.Write(data) //nolint:wrapcheck // Pass-through wrapper
}

func TestResponseACKProfileBehavior(t *testing.T) {
	tests := []struct {
		name        string
		profile     deviceProfile
		wantHostACK bool
	}{
		{name: "generic UART sends response ACK", profile: profileGeneric, wantHostACK: true},
		{name: "PN532Killer omits response ACK", profile: profilePN532Killer, wantHostACK: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			port := &recordingSerialPort{Port: NewMockSerialPort(virt.NewVirtualPN532())}
			transport := &Transport{
				port:           port,
				portName:       "mock://profile-test",
				currentTimeout: getReadTimeout(),
				profile:        tt.profile,
			}

			_, err := transport.SendCommand(context.Background(), 0x02, nil)
			require.NoError(t, err)

			hasHostACK := false
			for _, write := range port.writes {
				if bytes.Equal(write, ackFrame) {
					hasHostACK = true
					break
				}
			}
			assert.Equal(t, tt.wantHostACK, hasHostACK)
		})
	}
}

func TestFirstCommandAbortsPendingCommand(t *testing.T) {
	port := &recordingSerialPort{Port: NewMockSerialPort(virt.NewVirtualPN532())}
	transport := &Transport{
		port:           port,
		portName:       "mock://abort-test",
		currentTimeout: getReadTimeout(),
	}

	_, err := transport.SendCommand(context.Background(), 0x02, nil)
	require.NoError(t, err)
	_, err = transport.SendCommand(context.Background(), 0x02, nil)
	require.NoError(t, err)

	// Host ACKs written before each command frame.
	var acksBeforeFrames []int
	acks := 0
	for _, write := range port.writes {
		switch {
		case bytes.Equal(write, ackFrame):
			acks++
		case len(write) > 6 && write[0] == 0x00 && write[1] == 0x00 && write[2] == 0xFF:
			acksBeforeFrames = append(acksBeforeFrames, acks)
			acks = 0
		}
	}
	// The first frame follows the abort; the second follows only the ACK of
	// the first response, so the abort is not repeated.
	assert.Equal(t, []int{1, 1}, acksBeforeFrames)
}

// badACKPort passes every write through except the host ACK frame.
type badACKPort struct {
	serial.Port
	err error
}

func (p *badACKPort) Write(data []byte) (int, error) {
	if bytes.Equal(data, ackFrame) {
		return 0, p.err
	}
	return p.Port.Write(data) //nolint:wrapcheck // Pass-through wrapper
}

func TestAbortPendingCommandFailures(t *testing.T) {
	newTransport := func(port serial.Port) *Transport {
		return &Transport{port: port, portName: "mock://abort-failure", currentTimeout: getReadTimeout()}
	}

	// A failed or short write of the abort fails the command.
	for _, writeErr := range []error{errors.New("write failed"), nil} {
		transport := newTransport(&badACKPort{Port: NewMockSerialPort(virt.NewVirtualPN532()), err: writeErr})
		_, err := transport.SendCommand(context.Background(), 0x02, nil)
		require.Error(t, err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	transport := newTransport(NewMockSerialPort(virt.NewVirtualPN532()))
	require.ErrorIs(t, transport.abortPendingCommand(ctx), context.Canceled)
}
