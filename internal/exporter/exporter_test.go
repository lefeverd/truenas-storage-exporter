package exporter

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/require"
)

// fakeCollector exports nothing; its Run returns err.
type fakeCollector struct {
	name string
	err  error
}

func (f *fakeCollector) Name() string                     { return f.name }
func (f *fakeCollector) Run(context.Context) error        { return f.err }
func (f *fakeCollector) Describe(chan<- *prometheus.Desc) {}
func (f *fakeCollector) Collect(chan<- prometheus.Metric) {}

type fakeClock struct{ now time.Time }

func (c *fakeClock) Now() time.Time { return c.now }

func newExporter(t *testing.T, clock *fakeClock, collectors ...Collector) (*Exporter, *prometheus.Registry) {
	t.Helper()
	reg := prometheus.NewPedanticRegistry()
	e := New(reg, slog.New(slog.NewTextHandler(io.Discard, nil)), clock.Now)
	for _, c := range collectors {
		require.NoError(t, e.Add(c))
	}
	return e, reg
}

func requireExporterMetrics(t *testing.T, reg prometheus.Gatherer, expected string) {
	t.Helper()
	require.NoError(t, testutil.GatherAndCompare(reg, strings.NewReader(expected),
		"truenas_storage_exporter_collector_success", "truenas_storage_exporter_collector_last_success_timestamp_seconds"))
}

func TestExporter_CollectorsStartAsNeverSucceeded(t *testing.T) {
	_, reg := newExporter(t, &fakeClock{now: time.Unix(1000, 0)}, &fakeCollector{name: "selftest"}, &fakeCollector{name: "zfs"})

	requireExporterMetrics(t, reg, `
# HELP truenas_storage_exporter_collector_last_success_timestamp_seconds Unix time of the collector's last successful run (0 if none yet).
# TYPE truenas_storage_exporter_collector_last_success_timestamp_seconds gauge
truenas_storage_exporter_collector_last_success_timestamp_seconds{collector="selftest"} 0
truenas_storage_exporter_collector_last_success_timestamp_seconds{collector="zfs"} 0
# HELP truenas_storage_exporter_collector_success Whether the collector's last run succeeded.
# TYPE truenas_storage_exporter_collector_success gauge
truenas_storage_exporter_collector_success{collector="selftest"} 0
truenas_storage_exporter_collector_success{collector="zfs"} 0
`)
}

func TestExporter_SuccessfulRunRecordsItsTime(t *testing.T) {
	clock := &fakeClock{now: time.Unix(1000, 0)}
	c := &fakeCollector{name: "selftest"}
	e, reg := newExporter(t, clock, c)
	clock.now = time.Unix(1796656954, 500_000_000)

	e.RunOnce(context.Background(), c)

	requireExporterMetrics(t, reg, `
# HELP truenas_storage_exporter_collector_last_success_timestamp_seconds Unix time of the collector's last successful run (0 if none yet).
# TYPE truenas_storage_exporter_collector_last_success_timestamp_seconds gauge
truenas_storage_exporter_collector_last_success_timestamp_seconds{collector="selftest"} 1.7966569545e+09
# HELP truenas_storage_exporter_collector_success Whether the collector's last run succeeded.
# TYPE truenas_storage_exporter_collector_success gauge
truenas_storage_exporter_collector_success{collector="selftest"} 1
`)
}

func TestExporter_FailedRunKeepsTheLastSuccessTime(t *testing.T) {
	clock := &fakeClock{now: time.Unix(1000, 0)}
	c := &fakeCollector{name: "selftest"}
	e, reg := newExporter(t, clock, c)
	clock.now = time.Unix(2000, 0)
	e.RunOnce(context.Background(), c)

	clock.now = time.Unix(3000, 0)
	c.err = errors.New("smartctl --scan: exit status 1")
	e.RunOnce(context.Background(), c)

	requireExporterMetrics(t, reg, `
# HELP truenas_storage_exporter_collector_last_success_timestamp_seconds Unix time of the collector's last successful run (0 if none yet).
# TYPE truenas_storage_exporter_collector_last_success_timestamp_seconds gauge
truenas_storage_exporter_collector_last_success_timestamp_seconds{collector="selftest"} 2000
# HELP truenas_storage_exporter_collector_success Whether the collector's last run succeeded.
# TYPE truenas_storage_exporter_collector_success gauge
truenas_storage_exporter_collector_success{collector="selftest"} 0
`)
}
