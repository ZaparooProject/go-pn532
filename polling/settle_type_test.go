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
	"testing"

	"github.com/ZaparooProject/go-pn532"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSettleTagType(t *testing.T) {
	t.Parallel()

	uid := []byte{0x04, 0x80, 0x7B, 0x0A, 0xC0, 0x1C, 0x91}
	reply := func(sak byte) []byte {
		return append([]byte{0x4B, 0x01, 0x01, 0x00, 0x44, sak, 0x07}, uid...)
	}
	none := []byte{0x4B, 0x00}

	tests := []struct {
		wantErr error
		name    string
		present string
		want    pn532.TagType
		replies [][]byte
		polls   int
	}{
		{name: "known type is reported at once", replies: [][]byte{reply(0x00)}, polls: 1, want: pn532.TagTypeNTAG},
		{
			name: "garbled type is detected again", replies: [][]byte{reply(0xA5), reply(0x00)},
			polls: 2, want: pn532.TagTypeNTAG,
		},
		{
			name: "a card that keeps changing its answer", polls: 1 + typeRechecks, want: pn532.TagTypeUnknown,
			replies: [][]byte{reply(0xA5), reply(0x5A), reply(0xA4), reply(0x4A)},
		},
		{
			name: "the same unknown type twice is believed", replies: [][]byte{reply(0x20), reply(0x20)},
			polls: 2, want: pn532.TagTypeUnknown,
		},
		{
			name: "an unknown card already reported is not checked again", replies: [][]byte{reply(0x20)},
			present: "04807b0ac01c91", polls: 1, want: pn532.TagTypeUnknown,
		},
		{name: "a card that has gone", replies: [][]byte{reply(0xA5), none}, polls: 2, wantErr: ErrNoTagInPoll},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			device, mock := createMockDeviceWithTransport(t)
			mock.SetResponse(0x32, []byte{0x33})
			mock.QueueResponses(0x4A, tt.replies...)
			session := NewSession(device, nil)
			session.state.Present = tt.present != ""
			session.state.LastUID = tt.present
			before := mock.GetCallCount(0x4A)

			tag, err := session.performSinglePoll(context.Background())
			require.NoError(t, err)
			tag, err = session.settleTagType(context.Background(), tag)

			assert.Equal(t, tt.polls, mock.GetCallCount(0x4A)-before)
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				assert.False(t, session.lastMissAt.IsZero(), "the miss counts toward removal")
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, tag.Type)
		})
	}
}
