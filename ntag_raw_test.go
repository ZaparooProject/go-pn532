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

	"github.com/ZaparooProject/go-pn532/internal/syncutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type transportCall struct {
	data []byte
	cmd  byte
}

type rawType2Transport struct {
	*MockTransport
	calls []transportCall
	mu    syncutil.Mutex
}

func newRawType2Device(t *testing.T) (*Device, *rawType2Transport) {
	t.Helper()
	transport := &rawType2Transport{MockTransport: NewMockTransport()}
	transport.SelectTarget()
	device, err := New(transport)
	require.NoError(t, err)
	return device, transport
}

func (t *rawType2Transport) SendCommand(ctx context.Context, cmd byte, data []byte) ([]byte, error) {
	t.mu.Lock()
	t.calls = append(t.calls, transportCall{cmd: cmd, data: append([]byte(nil), data...)})
	t.mu.Unlock()
	return t.MockTransport.SendCommand(ctx, cmd, data)
}

func (*rawType2Transport) HasCapability(capability TransportCapability) bool {
	return capability == CapabilityRequiresRawType2Commands || capability == CapabilityAutoPollNative
}

func (t *rawType2Transport) commandData(cmd byte) [][]byte {
	t.mu.Lock()
	defer t.mu.Unlock()
	var data [][]byte
	for _, call := range t.calls {
		if call.cmd == cmd {
			data = append(data, call.data)
		}
	}
	return data
}

func TestCalculateCRCA(t *testing.T) {
	t.Parallel()

	assert.Equal(t, [2]byte{0x26, 0xEE}, calculateCRCA([]byte{ntagCmdRead, 0x04}))
}

func TestNTAGTagRawType2ReadBlock(t *testing.T) {
	t.Parallel()

	device, transport := newRawType2Device(t)
	response := []byte{
		0x43, 0x00,
		0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x07, 0x08,
		0x09, 0x0A, 0x0B, 0x0C, 0x0D, 0x0E, 0x0F, 0x10,
		0xAA, 0xBB, // Optional card CRC is not part of the returned block.
	}
	transport.SetResponse(cmdInCommunicateThru, response)

	tag := NewNTAGTag(device, []byte{0x04, 0x12, 0x34, 0x56, 0x78, 0x9A, 0xBC}, 0)
	data, err := tag.ReadBlock(context.Background(), 4)

	require.NoError(t, err)
	assert.Equal(t, []byte{0x01, 0x02, 0x03, 0x04}, data)
	assert.Equal(t, [][]byte{{ntagCmdRead, 0x04, 0x26, 0xEE}}, transport.commandData(cmdInCommunicateThru))
	assert.Zero(t, transport.GetCallCount(cmdInDataExchange))
	assert.Zero(t, transport.GetCallCount(cmdInSelect))
}

func TestNTAGTagRawType2ReadBlockRetries(t *testing.T) {
	t.Parallel()

	success := []byte{
		0x43, 0x00,
		0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x07, 0x08,
		0x09, 0x0A, 0x0B, 0x0C, 0x0D, 0x0E, 0x0F, 0x10,
	}
	short := []byte{0x43, 0x00, 0x01, 0x02}

	tests := []struct {
		name            string
		responses       [][]byte
		wantData        []byte
		wantCalls       int
		wantError       bool
		wantReadFailure bool
	}{
		{
			name:      "short response recovers",
			responses: [][]byte{short, success},
			wantData:  []byte{0x01, 0x02, 0x03, 0x04},
			wantCalls: 2,
		},
		{
			name:      "transient RF error recovers",
			responses: [][]byte{{0x43, 0x02}, success},
			wantData:  []byte{0x01, 0x02, 0x03, 0x04},
			wantCalls: 2,
		},
		{
			name:            "short response exhausts retries",
			responses:       [][]byte{short, short, short},
			wantCalls:       NTAGBlockReadRetries,
			wantError:       true,
			wantReadFailure: true,
		},
		{
			name:      "permanent error is not retried",
			responses: [][]byte{{0x43, 0x14}},
			wantCalls: 1,
			wantError: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			device, transport := newRawType2Device(t)
			transport.QueueResponses(cmdInCommunicateThru, tt.responses...)
			tag := NewNTAGTag(device, []byte{0x04, 0x12, 0x34, 0x56, 0x78, 0x9A, 0xBC}, 0)

			data, err := tag.readBlockWithRetry(context.Background(), 4)
			if tt.wantError {
				require.Error(t, err)
				assert.Equal(t, tt.wantReadFailure, errors.Is(err, ErrTagReadFailed))
			} else {
				require.NoError(t, err)
				assert.Equal(t, tt.wantData, data)
			}
			assert.Len(t, transport.commandData(cmdInCommunicateThru), tt.wantCalls)
			assert.Zero(t, transport.GetCallCount(cmdInDataExchange))
		})
	}
}

func TestNTAGTagRawType2WriteResponses(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		errorContains string
		response      []byte
	}{
		{name: "ACK", response: []byte{0x43, 0x00, 0x0A}},
		{name: "missing ACK", response: []byte{0x43, 0x00}, errorContains: "missing Type 2 ACK"},
		{name: "NAK", response: []byte{0x43, 0x00, 0x00}, errorContains: "Type 2 NAK"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			device, transport := newRawType2Device(t)
			transport.SetResponse(cmdInCommunicateThru, tt.response)
			tag := NewNTAGTag(device, []byte{0x04, 0x12, 0x34, 0x56, 0x78, 0x9A, 0xBC}, 0)
			tag.tagType = NTAGType213

			err := tag.WriteBlock(context.Background(), 4, []byte{1, 2, 3, 4})
			if tt.errorContains == "" {
				require.NoError(t, err)
			} else {
				require.ErrorContains(t, err, tt.errorContains)
			}
			assert.Equal(t, [][]byte{{ntagCmdWrite, 0x04, 1, 2, 3, 4, 0x78, 0x57}},
				transport.commandData(cmdInCommunicateThru))
			assert.Zero(t, transport.GetCallCount(cmdInDataExchange))
		})
	}
}

func TestNTAGTagRawType2WriteFramingStatusRequiresReadback(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name             string
		wantError        string
		readbackResponse []byte
	}{
		{
			name:             "matching readback",
			readbackResponse: []byte{0x43, 0x00, 1, 2, 3, 4, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0},
		},
		{
			name:             "mismatched readback",
			readbackResponse: []byte{0x43, 0x00, 1, 2, 3, 5, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0},
			wantError:        "verification failed",
		},
		{
			name:             "readback failure",
			readbackResponse: []byte{0x43, 0x01},
			wantError:        "verification read failed",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			device, transport := newRawType2Device(t)
			transport.QueueResponses(cmdInCommunicateThru, []byte{0x43, 0x05}, tt.readbackResponse)
			tag := NewNTAGTag(device, []byte{0x04, 0x12, 0x34, 0x56, 0x78, 0x9A, 0xBC}, 0)
			tag.tagType = NTAGType213

			err := tag.WriteBlock(context.Background(), 4, []byte{1, 2, 3, 4})
			if tt.wantError == "" {
				require.NoError(t, err)
			} else {
				require.ErrorContains(t, err, tt.wantError)
			}
			assert.Equal(t, [][]byte{
				{ntagCmdWrite, 0x04, 1, 2, 3, 4, 0x78, 0x57},
				{ntagCmdRead, 0x04, 0x26, 0xEE},
			}, transport.commandData(cmdInCommunicateThru))
			assert.Zero(t, transport.GetCallCount(cmdInDataExchange))
		})
	}
}

func TestNTAGTagRawType2SpecialCommands(t *testing.T) {
	t.Parallel()

	t.Run("FastRead", func(t *testing.T) {
		t.Parallel()
		device, transport := newRawType2Device(t)
		transport.SetResponse(cmdInCommunicateThru, []byte{0x43, 0x00, 1, 2, 3, 4, 0xAA, 0xBB})
		tag := NewNTAGTag(device, nil, 0)

		data, err := tag.FastRead(context.Background(), 4, 4)
		require.NoError(t, err)
		assert.Equal(t, []byte{1, 2, 3, 4}, data)
		assert.Equal(t, [][]byte{{ntagCmdFastRead, 4, 4, 0x84, 0x71}}, transport.commandData(cmdInCommunicateThru))
	})

	t.Run("GetVersion", func(t *testing.T) {
		t.Parallel()
		device, transport := newRawType2Device(t)
		versionData := []byte{0x00, 0x04, 0x04, 0x02, 0x01, 0x00, 0x0F, 0x03, 0xAA, 0xBB}
		transport.SetResponse(cmdInCommunicateThru, append([]byte{0x43, 0x00}, versionData...))
		tag := NewNTAGTag(device, nil, 0)

		version, err := tag.GetVersion(context.Background())
		require.NoError(t, err)
		assert.Equal(t, NTAGType213, version.GetNTAGType())
		assert.Equal(t, [][]byte{{ntagCmdGetVersion, 0xF8, 0x32}}, transport.commandData(cmdInCommunicateThru))
	})

	t.Run("PwdAuth", func(t *testing.T) {
		t.Parallel()
		device, transport := newRawType2Device(t)
		transport.SetResponse(cmdInCommunicateThru, []byte{0x43, 0x00, 0x12, 0x34, 0xAA, 0xBB})
		tag := NewNTAGTag(device, nil, 0)

		pack, err := tag.PwdAuth(context.Background(), []byte{1, 2, 3, 4})
		require.NoError(t, err)
		assert.Equal(t, []byte{0x12, 0x34}, pack)
		command := []byte{ntagCmdPwdAuth, 1, 2, 3, 4}
		assert.Equal(t, appendCRCA(command), transport.commandData(cmdInCommunicateThru)[0])
	})
}

func TestNTAGTagRawType2ReadNDEF(t *testing.T) {
	t.Parallel()

	device, transport := newRawType2Device(t)
	ndefData := []byte{
		0x03, 0x0D, 0xD1, 0x01, 0x09, 0x54, 0x02, 0x65,
		0x6E, 0x48, 0x65, 0x6C, 0x6C, 0x6F, 0x21, 0xFE,
	}
	headerResponse := append([]byte{0x43, 0x00}, ndefData...)
	headerResponse = append(headerResponse, 0xAA, 0xBB)
	transport.QueueResponse(cmdInCommunicateThru, headerResponse)
	for offset := 0; offset < len(ndefData); offset += ntagBlockSize {
		readData := make([]byte, 16)
		copy(readData, ndefData[offset:])
		blockResponse := append([]byte{0x43, 0x00}, readData...)
		transport.QueueResponse(cmdInCommunicateThru, append(blockResponse, 0xCC, 0xDD))
	}

	tag := NewNTAGTag(device, []byte{0x04, 0x12, 0x34, 0x56, 0x78, 0x9A, 0xBC}, 0)
	tag.tagType = NTAGType213
	message, err := tag.ReadNDEF(context.Background())

	require.NoError(t, err)
	require.Len(t, message.Records, 1)
	assert.Equal(t, "Hello!", message.Records[0].Text)
	commands := transport.commandData(cmdInCommunicateThru)
	require.Len(t, commands, 5)
	for _, command := range commands {
		assert.Equal(t, byte(ntagCmdRead), command[0])
	}
	assert.Zero(t, transport.GetCallCount(cmdInDataExchange))
	assert.Zero(t, transport.GetCallCount(cmdInSelect))
}

func TestNTAGTagRawType2WriteNDEFAndVerify(t *testing.T) {
	t.Parallel()

	device, transport := newRawType2Device(t)
	message := &NDEFMessage{Records: []NDEFRecord{{Type: NDEFTypeText, Text: "Killer"}}}
	encoded, err := BuildNDEFMessageEx(message.Records)
	require.NoError(t, err)
	blocks := (len(encoded) + ntagBlockSize - 1) / ntagBlockSize

	for range blocks {
		transport.QueueResponse(cmdInCommunicateThru, []byte{0x43, 0x00, 0x0A})
	}
	// Verification reads four pages per READ, as a real tag answers.
	reads := (blocks + ntagPagesPerRead - 1) / ntagPagesPerRead
	for i := range reads {
		responseData := make([]byte, ntagPagesPerRead*ntagBlockSize)
		start := i * ntagPagesPerRead * ntagBlockSize
		if start < len(encoded) {
			copy(responseData, encoded[start:])
		}
		response := append([]byte{0x43, 0x00}, responseData...)
		transport.QueueResponse(cmdInCommunicateThru, append(response, 0xAA, 0xBB))
	}
	// WriteNDEF reads the capability container last; this tag has one.
	container := make([]byte, 16)
	copy(container, []byte{0xE1, 0x10, 0x12, 0x00})
	transport.QueueResponse(cmdInCommunicateThru, append([]byte{0x43, 0x00}, container...))

	tag := NewNTAGTag(device, []byte{0x04, 0x12, 0x34, 0x56, 0x78, 0x9A, 0xBC}, 0)
	tag.tagType = NTAGType213
	require.NoError(t, tag.WriteNDEF(context.Background(), message))
	assert.Equal(t, blocks+reads+1, transport.GetCallCount(cmdInCommunicateThru))
	assert.Zero(t, transport.GetCallCount(cmdInDataExchange))
}

func TestNTAGTagRawType2VerifyAcceptsSinglePageResponses(t *testing.T) {
	t.Parallel()

	device, transport := newRawType2Device(t)
	transport.SetResponse(cmdInCommunicateThru, []byte{0x43, 0x00, 0x01, 0x02, 0x03, 0x04})

	tag := NewNTAGTag(device, []byte{0x04, 0x12, 0x34, 0x56, 0x78, 0x9A, 0xBC}, 0)
	tag.tagType = NTAGType213
	require.NoError(t, tag.verifyWrittenData(context.Background(), []byte{1, 2, 3, 4}, 4))
	// One four-page read that came back short, then the page on its own.
	assert.Equal(t, 2, transport.GetCallCount(cmdInCommunicateThru))
}
