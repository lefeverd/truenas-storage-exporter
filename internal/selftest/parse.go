// Package selftest reads the SMART self-test log of every disk with smartctl and exports, per
// disk and test type (short, long), the power-on hour of the newest test that completed without
// error and the outcome of the newest finished test.
package selftest

import (
	"encoding/json"
	"errors"
	"fmt"
)

// TypeResult is what a disk's self-test log says about one test type.
type TypeResult struct {
	// Completed reports whether any entry of this type completed without error; if so,
	// LastCompletedHours is the power-on hour of the newest one.
	Completed          bool
	LastCompletedHours int64
	// LatestPassed and LatestStatus describe the newest finished entry of this type, whatever
	// its outcome.
	LatestPassed bool
	LatestStatus string
}

// Log maps a test type ("short", "long") to its result. Types without any entry are absent.
type Log map[string]TypeResult

// ErrNoSelfTestLog means smartctl's output holds no self-test log: the read failed.
var ErrNoSelfTestLog = errors.New("no self-test log in smartctl output")

// Status codes, after normalisation (see entries).
const (
	statusCompleted  = 0
	statusInProgress = 15 // ATA: in progress. NVMe: entry not used (smartctl already skips those).
)

// Test type codes. ATA lifetime_hours is 16 bits and wraps at 65535 h (~7.5 years); not handled,
// the current HDDs are far from it. NVMe power_on_hours doesn't wrap.
var (
	ataTypes  = map[int]string{1: "short", 2: "long"}
	nvmeTypes = map[int]string{1: "short", 2: "long"}
)

// Only the fields used are declared, so unrelated changes in smartctl's JSON between versions
// don't matter.
type document struct {
	ATA *struct {
		Standard struct {
			Table []struct {
				Type struct {
					Value int `json:"value"`
				} `json:"type"`
				Status struct {
					Value  int    `json:"value"`
					String string `json:"string"`
				} `json:"status"`
				LifetimeHours int64 `json:"lifetime_hours"`
			} `json:"table"`
		} `json:"standard"`
	} `json:"ata_smart_self_test_log"`
	NVMe *struct {
		Table []struct {
			SelfTestCode struct {
				Value int `json:"value"`
			} `json:"self_test_code"`
			SelfTestResult struct {
				Value  int    `json:"value"`
				String string `json:"string"`
			} `json:"self_test_result"`
			PowerOnHours int64 `json:"power_on_hours"`
		} `json:"table"`
	} `json:"nvme_self_test_log"`
}

type entry struct {
	kind   string // "" for types that aren't tracked
	code   int
	status string
	hours  int64
}

// entries returns the log's entries newest first (smartctl's order), with a normalised status
// code: smartctl gives the whole ATA status byte (low nibble: remaining tenths), but NVMe's
// result already masked to 4 bits.
func (d *document) entries() ([]entry, error) {
	var out []entry
	switch {
	case d.ATA != nil:
		for _, e := range d.ATA.Standard.Table {
			out = append(out, entry{ataTypes[e.Type.Value], e.Status.Value >> 4, e.Status.String, e.LifetimeHours})
		}
	case d.NVMe != nil:
		for _, e := range d.NVMe.Table {
			out = append(out, entry{nvmeTypes[e.SelfTestCode.Value], e.SelfTestResult.Value, e.SelfTestResult.String, e.PowerOnHours})
		}
	default:
		return nil, ErrNoSelfTestLog
	}
	return out, nil
}

// Parse reads the output of `smartctl --json -l selftest <device>`.
func Parse(doc []byte) (Log, error) {
	var d document
	if err := json.Unmarshal(doc, &d); err != nil {
		return nil, fmt.Errorf("parsing smartctl output: %w", err)
	}
	entries, err := d.entries()
	if err != nil {
		return nil, err
	}

	log := Log{}
	for _, e := range entries {
		if e.kind == "" || e.code == statusInProgress {
			continue
		}
		r, seen := log[e.kind]
		if !seen {
			r.LatestPassed = e.code == statusCompleted
			r.LatestStatus = e.status
		}
		if e.code == statusCompleted && !r.Completed {
			r.Completed = true
			r.LastCompletedHours = e.hours
		}
		log[e.kind] = r
	}
	return log, nil
}
