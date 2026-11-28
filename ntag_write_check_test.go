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

func ntagReadResponse(data []byte) []byte {
	return append([]byte{0x41, 0x00}, data...)
}

func TestNTAGWriteBoundaryCheckedOncePerTag(t *testing.T) {
	t.Parallel()

	device, transport := createMockDeviceWithTransport(t)
	transport.QueueResponses(cmdInDataExchange,
		ntagReadResponse(make([]byte, 16)), // page 45 answers: not an NTAG213
		[]byte{0x41, 0x00},                 // write page 45
		[]byte{0x41, 0x00},                 // write page 46
	)

	tag := NewNTAGTag(device, []byte{0x04, 0x12, 0x34, 0x56, 0x78, 0x9A, 0xBC}, 0)
	tag.tagType = NTAGType215
	page := []byte{1, 2, 3, 4}
	require.NoError(t, tag.WriteBlock(context.Background(), 45, page))
	require.NoError(t, tag.WriteBlock(context.Background(), 46, page))
	assert.Equal(t, 3, transport.GetCallCount(cmdInDataExchange))
}

func TestNTAGWriteBoundaryReportsSmallerTag(t *testing.T) {
	t.Parallel()

	device, transport := createMockDeviceWithTransport(t)
	transport.QueueResponses(cmdInDataExchange,
		[]byte{0x41, 0x01},                 // page 45 does not answer
		ntagReadResponse(make([]byte, 16)), // the capability container does
	)

	tag := NewNTAGTag(device, []byte{0x04, 0x12, 0x34, 0x56, 0x78, 0x9A, 0xBC}, 0)
	tag.tagType = NTAGType215
	err := tag.WriteBlock(context.Background(), 45, []byte{1, 2, 3, 4})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "appears to be NTAG213")
}

func TestNTAGWriteBoundaryReportsLostTag(t *testing.T) {
	t.Parallel()

	device, transport := createMockDeviceWithTransport(t)
	lost := errors.New("tag left the field")
	transport.SetError(cmdInDataExchange, lost)

	tag := NewNTAGTag(device, []byte{0x04, 0x12, 0x34, 0x56, 0x78, 0x9A, 0xBC}, 0)
	tag.tagType = NTAGType215
	err := tag.WriteBlock(context.Background(), 45, []byte{1, 2, 3, 4})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "tag stopped answering")
	assert.NotContains(t, err.Error(), "NTAG213")
	assert.ErrorIs(t, err, lost)
}

func TestNTAGVerifyReadsFourPagesPerCommand(t *testing.T) {
	t.Parallel()

	device, transport := createMockDeviceWithTransport(t)
	expected := make([]byte, 6*ntagBlockSize)
	for i := range expected {
		expected[i] = byte(i + 1)
	}
	first := make([]byte, 16)
	copy(first, expected[:16])
	second := make([]byte, 16)
	copy(second, expected[16:])
	transport.QueueResponses(cmdInDataExchange, ntagReadResponse(first), ntagReadResponse(second))

	tag := NewNTAGTag(device, []byte{0x04, 0x12, 0x34, 0x56, 0x78, 0x9A, 0xBC}, 0)
	tag.tagType = NTAGType213
	require.NoError(t, tag.verifyWrittenData(context.Background(), expected, 4))
	assert.Equal(t, 2, transport.GetCallCount(cmdInDataExchange))
}

func TestNTAGVerifyReportsMismatchedPage(t *testing.T) {
	t.Parallel()

	device, transport := createMockDeviceWithTransport(t)
	expected := make([]byte, 4*ntagBlockSize)
	got := make([]byte, 16)
	copy(got, expected)
	got[9] = 0xFF // page 6
	transport.QueueResponses(cmdInDataExchange, ntagReadResponse(got))

	tag := NewNTAGTag(device, []byte{0x04, 0x12, 0x34, 0x56, 0x78, 0x9A, 0xBC}, 0)
	tag.tagType = NTAGType213
	err := tag.verifyWrittenData(context.Background(), expected, 4)
	require.ErrorIs(t, err, ErrWriteVerificationFailed)
	assert.Contains(t, err.Error(), "block 6")
}

func TestNTAGVerifyContinuesAfterShortRead(t *testing.T) {
	t.Parallel()

	device, transport := createMockDeviceWithTransport(t)
	expected := []byte{1, 2, 3, 4, 5, 6, 7, 8}
	transport.QueueResponses(cmdInDataExchange,
		ntagReadResponse([]byte{1, 2, 3, 4}),
		ntagReadResponse([]byte{5, 6, 7, 8}),
	)

	tag := NewNTAGTag(device, []byte{0x04, 0x12, 0x34, 0x56, 0x78, 0x9A, 0xBC}, 0)
	tag.tagType = NTAGType213
	require.NoError(t, tag.verifyWrittenData(context.Background(), expected, 4))
	assert.Equal(t, 2, transport.GetCallCount(cmdInDataExchange))
}

// A clone that refuses READ through InDataExchange is verified page by page.
func TestNTAGVerifyReadsPageByPageAfterAuthError(t *testing.T) {
	t.Parallel()

	device, transport := createMockDeviceWithTransport(t)
	transport.QueueResponses(cmdInDataExchange, []byte{0x41, 0x14})
	transport.SetResponse(cmdInDataExchange, ntagReadResponse([]byte{1, 2, 3, 4}))

	tag := NewNTAGTag(device, []byte{0x04, 0x12, 0x34, 0x56, 0x78, 0x9A, 0xBC}, 0)
	tag.tagType = NTAGType213
	require.NoError(t, tag.verifyWrittenData(context.Background(), []byte{1, 2, 3, 4}, 4))
}

func TestNTAGVerifyReportsFailedReads(t *testing.T) {
	t.Parallel()

	tests := map[string]func(*MockTransport){
		"no whole page": func(transport *MockTransport) {
			transport.SetResponse(cmdInDataExchange, ntagReadResponse([]byte{1, 2}))
		},
		"read error": func(transport *MockTransport) {
			transport.SetError(cmdInDataExchange, errors.New("tag left the field"))
		},
	}
	for name, setup := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			device, transport := createMockDeviceWithTransport(t)
			setup(transport)

			tag := NewNTAGTag(device, []byte{0x04, 0x12, 0x34, 0x56, 0x78, 0x9A, 0xBC}, 0)
			tag.tagType = NTAGType213
			err := tag.verifyWrittenData(context.Background(), []byte{1, 2, 3, 4}, 4)
			require.ErrorIs(t, err, ErrTagReadFailed)
		})
	}
}

func TestNTAGVerifyReportsFailedRawRead(t *testing.T) {
	t.Parallel()

	device, transport := newRawType2Device(t)
	transport.SetError(cmdInCommunicateThru, errors.New("tag left the field"))

	tag := NewNTAGTag(device, []byte{0x04, 0x12, 0x34, 0x56, 0x78, 0x9A, 0xBC}, 0)
	tag.tagType = NTAGType213
	err := tag.verifyWrittenData(context.Background(), []byte{1, 2, 3, 4}, 4)
	require.ErrorIs(t, err, ErrTagReadFailed)
}
