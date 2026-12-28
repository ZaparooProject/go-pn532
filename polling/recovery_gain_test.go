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

type fixedRecoverer struct{ device *pn532.Device }

func (*fixedRecoverer) AttemptRecovery(context.Context) error { return nil }
func (r *fixedRecoverer) GetDevice() *pn532.Device            { return r.device }

func TestAttemptSleepRecovery_RestoresReceiverGain(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		gain      int
		ownGain   int
		want      int
		newDevice bool
	}{
		{name: "same device", gain: 33, want: 33},
		{name: "new device", gain: 33, newDevice: true, want: 33},
		{name: "new device with its own gain", gain: 33, newDevice: true, ownGain: 23, want: 23},
		{name: "never set", want: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			device, mock := createMockDeviceWithTransport(t)
			mock.SetResponse(0x32, []byte{0x33})
			if tt.gain != 0 {
				require.NoError(t, device.SetReceiverGain(context.Background(), tt.gain))
			}
			session := NewSession(device, nil)
			recovered, recoveredMock := device, mock
			if tt.newDevice {
				recovered, recoveredMock = createMockDeviceWithTransport(t)
				recoveredMock.SetResponse(0x32, []byte{0x33})
				if tt.ownGain != 0 {
					require.NoError(t, recovered.SetReceiverGain(context.Background(), tt.ownGain))
				}
			}
			before := recoveredMock.GetCallCount(0x32)

			require.NoError(t, session.attemptSleepRecovery(context.Background(), &fixedRecoverer{device: recovered}))

			assert.Equal(t, tt.want, session.device.ReceiverGain())
			sent := recoveredMock.GetCallCount(0x32) - before
			if tt.want == 0 {
				assert.Zero(t, sent, "a gain that was never set sends nothing")
			} else {
				assert.Equal(t, 1, sent)
			}
		})
	}
}
