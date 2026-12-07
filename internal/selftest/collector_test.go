package selftest

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/require"
)

func newCollector(t *testing.T, smartctl Smartctl) (*Collector, *prometheus.Registry) {
	t.Helper()
	c := NewCollector(smartctl, slog.New(slog.NewTextHandler(io.Discard, nil)))
	reg := prometheus.NewPedanticRegistry()
	require.NoError(t, reg.Register(c))
	return c, reg
}

// The expected text is the Python exporter's exact output for the same input
// (lefeverd/homelab-infra, truenas/apps/smartctl-exporter/tests): same metric names, HELP, label
// names and values. Only the order differs: client_golang sorts label names (status before type)
// and metric families; the comparison ignores the latter.
func TestCollector_ExportsTheSameMetricsAsThePythonExporter(t *testing.T) {
	c, reg := newCollector(t, &fakeSmartctl{t: t, scan: scanOf(t, "sda", "nvme0"), devices: map[string]reply{
		"/dev/sda":   fixture(t, "7.5", "sda"),
		"/dev/nvme0": fixture(t, "7.5", "nvme0"),
	}})

	require.NoError(t, c.Run(context.Background()))

	require.NoError(t, testutil.GatherAndCompare(reg, strings.NewReader(`
# HELP smartctl_selftest_read_success Whether the last attempt to read the disk's self-test log succeeded.
# TYPE smartctl_selftest_read_success gauge
smartctl_selftest_read_success{device="nvme0"} 1
smartctl_selftest_read_success{device="sda"} 1
# HELP smartctl_selftest_last_completed_power_on_hours Power-on hours when the newest self-test of this type completed without error.
# TYPE smartctl_selftest_last_completed_power_on_hours gauge
smartctl_selftest_last_completed_power_on_hours{device="nvme0",type="long"} 462
smartctl_selftest_last_completed_power_on_hours{device="nvme0",type="short"} 387
smartctl_selftest_last_completed_power_on_hours{device="sda",type="long"} 13814
smartctl_selftest_last_completed_power_on_hours{device="sda",type="short"} 13726
# HELP smartctl_selftest_latest_passed Whether the newest finished self-test of this type completed without error.
# TYPE smartctl_selftest_latest_passed gauge
smartctl_selftest_latest_passed{device="nvme0",status="Completed without error",type="long"} 1
smartctl_selftest_latest_passed{device="nvme0",status="Completed without error",type="short"} 1
smartctl_selftest_latest_passed{device="sda",status="Completed without error",type="long"} 1
smartctl_selftest_latest_passed{device="sda",status="Completed without error",type="short"} 1
`)))
}

func TestCollector_FailedReadWithoutHistoryOnlyExportsReadSuccess(t *testing.T) {
	c, reg := newCollector(t, &fakeSmartctl{t: t, scan: scanOf(t, "sdb", "sdd"), devices: map[string]reply{
		"/dev/sdb": {status: 2, stdout: []byte(`{}`)},
		// A failed test whose status needs escaping, and no completed one.
		"/dev/sdd": {stdout: ataLog(t, ataEntry(2, 0x70, `Completed: "read" failure`, 500))},
	}})

	require.NoError(t, c.Run(context.Background()))

	require.NoError(t, testutil.GatherAndCompare(reg, strings.NewReader(`
# HELP smartctl_selftest_read_success Whether the last attempt to read the disk's self-test log succeeded.
# TYPE smartctl_selftest_read_success gauge
smartctl_selftest_read_success{device="sdb"} 0
smartctl_selftest_read_success{device="sdd"} 1
# HELP smartctl_selftest_latest_passed Whether the newest finished self-test of this type completed without error.
# TYPE smartctl_selftest_latest_passed gauge
smartctl_selftest_latest_passed{device="sdd",status="Completed: \"read\" failure",type="long"} 0
`)))
}

func TestCollector_FailedRunKeepsServingThePreviousState(t *testing.T) {
	smartctl := &fakeSmartctl{t: t, scan: scanOf(t, "sda"), devices: map[string]reply{"/dev/sda": fixture(t, "7.5", "sda")}}
	c, reg := newCollector(t, smartctl)
	require.NoError(t, c.Run(context.Background()))
	before, err := testutil.GatherAndCount(reg)
	require.NoError(t, err)

	smartctl.scan = reply{status: 1}
	require.Error(t, c.Run(context.Background()))

	after, err := testutil.GatherAndCount(reg)
	require.NoError(t, err)
	require.Equal(t, before, after)
	require.Equal(t, 5, after) // read_success + 2 × last_completed + 2 × latest_passed
}

func TestCollector_ExportsNothingBeforeTheFirstRun(t *testing.T) {
	_, reg := newCollector(t, &fakeSmartctl{t: t})

	n, err := testutil.GatherAndCount(reg)

	require.NoError(t, err)
	require.Zero(t, n)
}
