package selftest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// reply is one canned smartctl run.
type reply struct {
	status int
	stdout []byte
	err    error
}

var standby = reply{status: standbyExitStatus}

// fakeSmartctl stands in for running smartctl: the scan reply, then one reply per device path.
type fakeSmartctl struct {
	t       *testing.T
	scan    reply
	devices map[string]reply
}

func (f *fakeSmartctl) Run(_ context.Context, args ...string) (int, []byte, error) {
	if args[0] == "--scan" {
		return f.scan.status, f.scan.stdout, f.scan.err
	}
	// Never wake a disk up: smartctl must be told to exit with standbyExitStatus instead.
	require.Equal(f.t, []string{"--json", "-n", fmt.Sprintf("standby,%d", standbyExitStatus), "-l", "selftest"}, args[:len(args)-1])
	r, ok := f.devices[args[len(args)-1]]
	require.True(f.t, ok, "unexpected device %q", args[len(args)-1])
	return r.status, r.stdout, r.err
}

// scanOf is `smartctl --scan --json` output listing the given device names.
func scanOf(t *testing.T, names ...string) reply {
	t.Helper()
	devices := []map[string]string{}
	for _, n := range names {
		devices = append(devices, map[string]string{"name": "/dev/" + n})
	}
	b, err := json.Marshal(map[string]any{"smartctl": map[string]any{"version": []int{7, 4}}, "devices": devices})
	require.NoError(t, err)
	return reply{stdout: b}
}

func fixture(t *testing.T, version, device string) reply {
	t.Helper()
	return reply{stdout: readFile(t, filepath.Join("testdata", "smartctl-"+version, device+".json"))}
}

func poll(t *testing.T, prev State, scan reply, devices map[string]reply) State {
	t.Helper()
	state, err := Poll(context.Background(), &fakeSmartctl{t: t, scan: scan, devices: devices}, prev)
	require.NoError(t, err)
	return state
}

func TestPoll_ReadsEveryScannedDisk(t *testing.T) {
	scan := fixture(t, "7.4", "scan")
	devices := map[string]reply{}
	for _, d := range []string{"sda", "sdb", "sdc", "nvme0", "nvme1"} {
		devices["/dev/"+d] = fixture(t, "7.4", d)
	}

	state := poll(t, State{}, scan, devices)

	assert.Equal(t, []string{"nvme0", "nvme1", "sda", "sdb", "sdc"}, state.DeviceNames())
	for _, d := range state.Devices {
		assert.True(t, d.ReadSuccess)
	}
	assert.Equal(t, TypeResult{Completed: true, LastCompletedHours: 13814, LatestPassed: true, LatestStatus: "Completed without error"}, state.Devices["sda"].Log["long"])
}

func TestPoll_ReportsSmartctlVersion(t *testing.T) {
	state := poll(t, State{}, scanOf(t), nil)

	assert.Equal(t, "7.4", state.SmartctlVersion)
}

func TestPoll_DiskInStandbyKeepsItsLastValues(t *testing.T) {
	first := poll(t, State{}, scanOf(t, "sda"), map[string]reply{"/dev/sda": fixture(t, "7.5", "sda")})

	second := poll(t, first, scanOf(t, "sda"), map[string]reply{"/dev/sda": standby})

	assert.Equal(t, first.Devices, second.Devices)
}

func TestPoll_DiskInStandbyNeverReadIsAbsent(t *testing.T) {
	state := poll(t, State{}, scanOf(t, "sda"), map[string]reply{"/dev/sda": standby})

	assert.Empty(t, state.Devices)
}

func TestPoll_ReadFailureIsFlaggedAndKeepsLastValues(t *testing.T) {
	failures := map[string]reply{
		"smartctl error":    {status: 2, stdout: []byte(`{"smartctl": {"exit_status": 2}}`)},
		"could not run":     {status: -1, err: errors.New("signal: killed")},
		"unparsable output": {status: 0, stdout: []byte(`garbage`)},
	}
	for name, failure := range failures {
		t.Run(name, func(t *testing.T) {
			ok := poll(t, State{}, scanOf(t, "nvme0"), map[string]reply{"/dev/nvme0": fixture(t, "7.5", "nvme0")})

			broken := poll(t, ok, scanOf(t, "nvme0"), map[string]reply{"/dev/nvme0": failure})

			assert.Equal(t, Device{ReadSuccess: false, Log: ok.Devices["nvme0"].Log}, broken.Devices["nvme0"])
		})
	}
}

func TestPoll_DiskNeverReadSuccessfullyOnlyReportsTheFailure(t *testing.T) {
	state := poll(t, State{}, scanOf(t, "sdb"), map[string]reply{"/dev/sdb": {status: 2, stdout: []byte(`{}`)}})

	assert.Equal(t, Device{ReadSuccess: false}, state.Devices["sdb"])
}

func TestPoll_NonZeroExitWithALogIsASuccessfulRead(t *testing.T) {
	// smartctl's exit status is a bit mask: e.g. bit 6 (64) = errors in the device error log. The
	// self-test log is still there and valid.
	r := fixture(t, "7.4", "sda")
	r.status = 64

	state := poll(t, State{}, scanOf(t, "sda"), map[string]reply{"/dev/sda": r})

	assert.True(t, state.Devices["sda"].ReadSuccess)
}

func TestPoll_DiskGoneFromTheScanIsDropped(t *testing.T) {
	before := poll(t, State{}, scanOf(t, "sda", "sdb"), map[string]reply{
		"/dev/sda": fixture(t, "7.5", "sda"), "/dev/sdb": fixture(t, "7.5", "sdc"),
	})

	after := poll(t, before, scanOf(t, "sda"), map[string]reply{"/dev/sda": fixture(t, "7.5", "sda")})

	assert.Equal(t, []string{"sda"}, after.DeviceNames())
}

func TestPoll_CancelledMidwayFailsTheRun(t *testing.T) {
	// At shutdown: the scan went through, then the remaining disk reads are cut short. They
	// aren't unreadable disks, and the run must not count as a success.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	smartctl := &fakeSmartctl{t: t, scan: scanOf(t, "sda"), devices: map[string]reply{
		"/dev/sda": {status: -1, err: context.Canceled},
	}}

	_, err := Poll(ctx, smartctl, State{})

	assert.ErrorIs(t, err, context.Canceled)
}

func TestPoll_FailedScanFailsTheRun(t *testing.T) {
	failures := map[string]reply{
		"could not run":     {status: -1, err: errors.New("exec: smartctl: not found")},
		"non-zero exit":     {status: 1, stdout: []byte(`{"smartctl": {"exit_status": 1}}`)},
		"unparsable output": {status: 0, stdout: []byte(`garbage`)},
	}
	for name, failure := range failures {
		t.Run(name, func(t *testing.T) {
			_, err := Poll(context.Background(), &fakeSmartctl{t: t, scan: failure}, State{})

			assert.Error(t, err)
		})
	}
}
