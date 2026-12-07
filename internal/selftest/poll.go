package selftest

import (
	"context"
	"encoding/json"
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"
)

// standbyExitStatus is what smartctl exits with, via `-n standby,3`, when a disk is in
// SLEEP/STANDBY: it isn't spun up. man smartctl suggests 3 as no other outcome produces it.
const standbyExitStatus = 3

// Smartctl runs smartctl with args and returns its exit status and stdout. err is set only when
// smartctl couldn't run to completion (not found, timeout, killed); a non-zero exit status alone
// is not an error.
type Smartctl interface {
	Run(ctx context.Context, args ...string) (exitStatus int, stdout []byte, err error)
}

// Device is the self-test state of one disk.
type Device struct {
	// ReadSuccess reports whether the last attempt to read the self-test log succeeded.
	ReadSuccess bool
	// Log is the self-test log from the last successful read (nil if there was none).
	Log Log
}

// State is the result of a Poll.
type State struct {
	// SmartctlVersion is the version of the smartctl that ran the scan, e.g. "7.4".
	SmartctlVersion string
	// Devices maps a kernel device name ("sda", "nvme0") to its state.
	Devices map[string]Device
}

// DeviceNames returns the device names, sorted.
func (s State) DeviceNames() []string {
	names := make([]string, 0, len(s.Devices))
	for name := range s.Devices {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

type scanResult struct {
	Smartctl struct {
		Version []int `json:"version"`
	} `json:"smartctl"`
	Devices []struct {
		Name string `json:"name"`
	} `json:"devices"`
}

// Poll reads the self-test log of every disk `smartctl --scan` finds, building on prev (the
// previous State):
//   - a disk in standby isn't woken up and keeps its previous values (absent if it had none);
//   - a disk whose log can't be read gets ReadSuccess false and keeps its previous log;
//   - disks no longer in the scan are dropped.
//
// It fails only when the scan itself fails or ctx is done: the previous State should then be
// kept as is.
func Poll(ctx context.Context, smartctl Smartctl, prev State) (State, error) {
	scan, err := runScan(ctx, smartctl)
	if err != nil {
		return State{}, err
	}

	state := State{SmartctlVersion: joinVersion(scan.Smartctl.Version), Devices: map[string]Device{}}
	for _, d := range scan.Devices {
		name := path.Base(d.Name)
		previous, known := prev.Devices[name]

		status, out, err := smartctl.Run(ctx, "--json", "-n", fmt.Sprintf("standby,%d", standbyExitStatus), "-l", "selftest", d.Name)
		if ctx.Err() != nil {
			// Cut short (shutdown): the disk isn't unreadable, and the run isn't complete.
			return State{}, ctx.Err()
		}
		if err == nil && status == standbyExitStatus {
			if known {
				state.Devices[name] = previous
			}
			continue
		}
		var log Log
		if err == nil {
			log, err = Parse(out)
		}
		if err != nil {
			state.Devices[name] = Device{ReadSuccess: false, Log: previous.Log}
			continue
		}
		state.Devices[name] = Device{ReadSuccess: true, Log: log}
	}
	return state, nil
}

func runScan(ctx context.Context, smartctl Smartctl) (scanResult, error) {
	var scan scanResult
	status, out, err := smartctl.Run(ctx, "--scan", "--json")
	if err != nil {
		return scan, fmt.Errorf("smartctl --scan: %w", err)
	}
	if status != 0 {
		return scan, fmt.Errorf("smartctl --scan: exit status %d", status)
	}
	if err := json.Unmarshal(out, &scan); err != nil {
		return scan, fmt.Errorf("smartctl --scan: parsing output: %w", err)
	}
	return scan, nil
}

func joinVersion(v []int) string {
	parts := make([]string, len(v))
	for i, n := range v {
		parts[i] = strconv.Itoa(n)
	}
	return strings.Join(parts, ".")
}
