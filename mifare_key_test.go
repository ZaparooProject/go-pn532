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
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMIFARETag_AuthUID(t *testing.T) {
	t.Parallel()

	device, _ := createMockDeviceWithTransport(t)

	single := newTestMIFARETag(device, []byte{0x04, 0x12, 0x34, 0x56}, 0x08)
	assert.Equal(t, []byte{0x04, 0x12, 0x34, 0x56}, single.authUID())

	// A double-size UID authenticates with its last four bytes.
	double := newTestMIFARETag(device, []byte{0x04, 0x11, 0x22, 0x33, 0x44, 0x55, 0x66}, 0x09)
	assert.Equal(t, []byte{0x33, 0x44, 0x55, 0x66}, double.authUID())
}

func TestMIFARETag_ReadBlockWithKey(t *testing.T) {
	t.Parallel()

	key := []byte{0x4B, 0x0B, 0x20, 0x10, 0x7C, 0xCB}
	block1 := []byte{
		0x00, 0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x07,
		0x08, 0x09, 0x0A, 0x0B, 0x0C, 0x0D, 0x0E, 0x0F,
	}

	t.Run("reads the block after authenticating", func(t *testing.T) {
		t.Parallel()

		device, mt := createMockDeviceWithTransport(t)
		mt.QueueResponses(0x40, []byte{0x41, 0x00}, append([]byte{0x41, 0x00}, block1...))

		tag := newTestMIFARETag(device, []byte{0x04, 0x12, 0x34, 0x56}, 0x08)
		got, err := tag.ReadBlockWithKey(context.Background(), 1, MIFAREKeyA, key)
		require.NoError(t, err)
		assert.Equal(t, block1, got)
		assert.Equal(t, 0, tag.lastAuthSector)
		assert.Equal(t, 2, mt.GetCallCount(0x40))
		assert.Equal(t, 1, mt.GetCallCount(cmdInDeselect), "selects the tag again first")
	})

	t.Run("reselects the tag when the key is wrong", func(t *testing.T) {
		t.Parallel()

		device, mt := createMockDeviceWithTransport(t)
		mt.QueueResponse(0x40, []byte{0x41, 0x14})

		tag := newTestMIFARETag(device, []byte{0x04, 0x12, 0x34, 0x56}, 0x08)
		_, err := tag.ReadBlockWithKey(context.Background(), 1, MIFAREKeyA, key)
		require.Error(t, err)
		assert.Equal(t, -1, tag.lastAuthSector)
		assert.Equal(t, 2, mt.GetCallCount(cmdInSelect), "selected before and after the failed key")
	})
}
