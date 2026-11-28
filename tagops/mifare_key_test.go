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

package tagops

import (
	"context"
	"testing"

	"github.com/ZaparooProject/go-pn532"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTagOperations_ReadMIFAREBlockWithKey(t *testing.T) {
	t.Parallel()

	key := []byte{0x4B, 0x0B, 0x20, 0x10, 0x7C, 0xCB}
	block1 := []byte{
		0x00, 0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x07,
		0x08, 0x09, 0x0A, 0x0B, 0x0C, 0x0D, 0x0E, 0x0F,
	}
	classic := func(t *testing.T, mt *pn532.MockTransport) *TagOperations {
		t.Helper()
		mt.SelectTarget()
		device, err := pn532.New(mt)
		require.NoError(t, err)
		return &TagOperations{
			device:         device,
			tagType:        pn532.TagTypeMIFARE,
			mifareInstance: pn532.NewMIFARETag(device, []byte{0x04, 0x12, 0x34, 0x56}, 0x08),
		}
	}

	t.Run("reads the block", func(t *testing.T) {
		t.Parallel()
		mt := pn532.NewMockTransport()
		mt.QueueResponses(0x40, []byte{0x41, 0x00}, append([]byte{0x41, 0x00}, block1...))

		got, err := classic(t, mt).ReadMIFAREBlockWithKey(context.Background(), 1, pn532.MIFAREKeyA, key)
		require.NoError(t, err)
		assert.Equal(t, block1, got)
	})

	t.Run("sends the key type, block, key and last four UID bytes", func(t *testing.T) {
		t.Parallel()
		transport := &rawTagopsTransport{MockTransport: pn532.NewMockTransport()}
		transport.SelectTarget()
		transport.QueueResponses(0x40, []byte{0x41, 0x00}, append([]byte{0x41, 0x00}, block1...))
		device, err := pn532.New(transport)
		require.NoError(t, err)
		uid := []byte{0x04, 0x12, 0x34, 0x56, 0x78, 0x9A, 0xBC}
		ops := &TagOperations{
			device:         device,
			tagType:        pn532.TagTypeMIFARE,
			mifareInstance: pn532.NewMIFARETag(device, uid, 0x08),
		}

		_, err = ops.ReadMIFAREBlockWithKey(context.Background(), 5, pn532.MIFAREKeyB, key)
		require.NoError(t, err)

		sent := transport.commandData(0x40)
		require.NotEmpty(t, sent)
		// Target 1, auth with key B, first block of sector 1, key, UID tail.
		want := make([]byte, 0, 3+len(key)+4)
		want = append(want, 0x01, 0x61, 0x04)
		want = append(want, key...)
		want = append(want, 0x56, 0x78, 0x9A, 0xBC)
		assert.Equal(t, want, sent[0])
	})

	t.Run("reports a wrong key", func(t *testing.T) {
		t.Parallel()
		mt := pn532.NewMockTransport()
		mt.QueueResponse(0x40, []byte{0x41, 0x14})

		_, err := classic(t, mt).ReadMIFAREBlockWithKey(context.Background(), 1, pn532.MIFAREKeyA, key)
		require.ErrorContains(t, err, "read block 1 with key")
	})

	t.Run("stops when the context is cancelled", func(t *testing.T) {
		t.Parallel()
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		_, err := classic(t, pn532.NewMockTransport()).ReadMIFAREBlockWithKey(ctx, 1, pn532.MIFAREKeyA, key)
		require.ErrorIs(t, err, context.Canceled)
	})

	t.Run("rejects other tag types", func(t *testing.T) {
		t.Parallel()
		ops := &TagOperations{tagType: pn532.TagTypeNTAG}

		_, err := ops.ReadMIFAREBlockWithKey(context.Background(), 1, pn532.MIFAREKeyA, key)
		require.ErrorIs(t, err, ErrUnsupportedTag)
	})
}
