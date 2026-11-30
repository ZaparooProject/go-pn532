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
	"encoding/hex"
	"time"
)

// AutoPollTarget defines the target type for InAutoPoll.
type AutoPollTarget byte

const (
	// AutoPollGeneric106kbps is the generic passive mode for ISO14443-4A, Mifare, DEP.
	AutoPollGeneric106kbps AutoPollTarget = 0x00
	// AutoPollGeneric212kbps is the generic passive mode for FeliCa, DEP.
	AutoPollGeneric212kbps AutoPollTarget = 0x01
	// AutoPollGeneric424kbps is the generic passive mode for FeliCa, DEP.
	AutoPollGeneric424kbps AutoPollTarget = 0x02

	// AutoPollISO14443B is for ISO14443-4B specific passive mode.
	AutoPollISO14443B AutoPollTarget = 0x03
	// AutoPollJewel is for Innovision Jewel tags.
	AutoPollJewel AutoPollTarget = 0x04
	// AutoPollMifare is for Mifare tags.
	AutoPollMifare AutoPollTarget = 0x10
	// AutoPollFeliCa212 is for FeliCa at 212 kbps.
	AutoPollFeliCa212 AutoPollTarget = 0x11
	// AutoPollFeliCa424 is for FeliCa at 424 kbps.
	AutoPollFeliCa424 AutoPollTarget = 0x12
	// AutoPollISO14443A is for ISO14443-4A.
	AutoPollISO14443A AutoPollTarget = 0x20
	// AutoPollISO14443B4 is for ISO14443-4B.
	AutoPollISO14443B4 AutoPollTarget = 0x23
)

// AutoPollResult contains the result of an InAutoPoll operation.
type AutoPollResult struct {
	TargetData []byte
	Type       AutoPollTarget
}

// ToDetectedTag converts an AutoPollResult to a DetectedTag.
// Handles UID extraction and tag type mapping.
func (a *AutoPollResult) ToDetectedTag() *DetectedTag {
	detected := &DetectedTag{
		Type:       a.mapToTagType(),
		TargetData: a.TargetData,
		DetectedAt: time.Now(),
	}

	if a.isTypeA() {
		if target, ok := parseTypeATarget(a.TargetData); ok {
			detected.ATQ = target.atq
			detected.SAK = target.sak
			detected.UIDBytes = target.uid
		}
	} else {
		detected.UIDBytes = a.extractUID()
	}
	detected.UID = hex.EncodeToString(detected.UIDBytes)

	return detected
}

// isTypeA reports whether the target answered as ISO14443 Type A.
func (a *AutoPollResult) isTypeA() bool {
	return a.Type == AutoPollGeneric106kbps || a.Type == AutoPollMifare || a.Type == AutoPollISO14443A
}

// typeATarget is the decoded data of an ISO14443 Type A target.
type typeATarget struct {
	atq []byte
	uid []byte
	sak byte
}

// Offsets in Type A target data: [Tg][SENS_RES(2)][SEL_RES][NFCID1 length]
// [NFCID1...], optionally followed by an ATS.
const (
	typeAATQOffset    = 1
	typeASAKOffset    = 3
	typeAUIDLenOffset = 4
	typeAUIDOffset    = 5
)

// parseTypeATarget decodes Type A target data. It returns false when the data
// is too short for the header or for the UID length it declares.
func parseTypeATarget(data []byte) (typeATarget, bool) {
	if len(data) < typeAUIDOffset {
		return typeATarget{}, false
	}
	end := typeAUIDOffset + int(data[typeAUIDLenOffset])
	if end == typeAUIDOffset || end > len(data) {
		return typeATarget{}, false
	}
	return typeATarget{
		atq: data[typeAATQOffset:typeASAKOffset],
		sak: data[typeASAKOffset],
		uid: data[typeAUIDOffset:end],
	}, true
}

// mapToTagType maps AutoPollTarget to appropriate TagType
func (a *AutoPollResult) mapToTagType() TagType {
	switch a.Type {
	case AutoPollGeneric106kbps, AutoPollISO14443A, AutoPollMifare:
		return a.determineTypeAType()
	case AutoPollFeliCa212, AutoPollFeliCa424, AutoPollGeneric212kbps, AutoPollGeneric424kbps:
		return TagTypeFeliCa
	case AutoPollISO14443B, AutoPollISO14443B4:
		// ISO14443-4B cards are less common, map to NTAG for compatibility
		return TagTypeNTAG
	case AutoPollJewel:
		// Jewel tags are quite different, but map to NTAG for now
		return TagTypeNTAG
	default:
		return TagTypeUnknown
	}
}

// determineTypeAType uses ATQ and SAK to distinguish MIFARE from NTAG. A
// target that matches neither is treated as NTAG. Data that cannot be decoded
// keeps the type AutoPoll was asked for.
func (a *AutoPollResult) determineTypeAType() TagType {
	target, ok := parseTypeATarget(a.TargetData)
	if !ok {
		if a.Type == AutoPollMifare {
			return TagTypeMIFARE
		}
		return TagTypeNTAG
	}

	if isStandardNTAGPattern(target.atq, target.sak) || isAdditionalNTAGPattern(target.atq, target.sak) {
		return TagTypeNTAG
	}

	if isMIFAREPattern(target.atq, target.sak) {
		return TagTypeMIFARE
	}

	return TagTypeNTAG
}

// isMIFAREPattern checks if ATQ/SAK matches known MIFARE patterns
func isMIFAREPattern(atq []byte, sak byte) bool {
	for _, p := range mifarePatterns {
		if atq[0] == p.atq[0] && atq[1] == p.atq[1] && sak == p.sak {
			return true
		}
	}
	return false
}

// extractUID returns the UID of a target that is not ISO14443 Type A: the
// first seven bytes of its data, or four when there are fewer.
func (a *AutoPollResult) extractUID() []byte {
	switch {
	case len(a.TargetData) < 4:
		return a.TargetData
	case len(a.TargetData) >= 7:
		return a.TargetData[:7]
	default:
		return a.TargetData[:4]
	}
}
