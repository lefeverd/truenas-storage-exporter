package selftest

import (
	"context"
	"log/slog"
	"sync"

	"github.com/prometheus/client_golang/prometheus"
)

var (
	readSuccessDesc = prometheus.NewDesc(
		"smartctl_selftest_read_success",
		"Whether the last attempt to read the disk's self-test log succeeded.",
		[]string{"device"}, nil)
	lastCompletedDesc = prometheus.NewDesc(
		"smartctl_selftest_last_completed_power_on_hours",
		"Power-on hours when the newest self-test of this type completed without error.",
		[]string{"device", "type"}, nil)
	latestPassedDesc = prometheus.NewDesc(
		"smartctl_selftest_latest_passed",
		"Whether the newest finished self-test of this type completed without error.",
		[]string{"device", "type", "status"}, nil)
)

// Collector polls the self-test logs on Run and exports the State of the last successful Run.
// Metrics are built from that snapshot on every scrape, so a dropped disk or a changed status
// leaves no stale series behind.
type Collector struct {
	smartctl Smartctl
	logger   *slog.Logger

	mu    sync.RWMutex
	state State
}

// NewCollector returns a Collector that reads the self-test logs with smartctl.
func NewCollector(smartctl Smartctl, logger *slog.Logger) *Collector {
	return &Collector{smartctl: smartctl, logger: logger}
}

// Name identifies the collector in the exporter's own metrics.
func (c *Collector) Name() string { return "selftest" }

// Run polls every disk once. On error, the previous State keeps being served.
func (c *Collector) Run(ctx context.Context) error {
	c.mu.RLock()
	prev := c.state
	c.mu.RUnlock()

	state, err := Poll(ctx, c.smartctl, prev)
	if err != nil {
		return err
	}
	if state.SmartctlVersion != prev.SmartctlVersion {
		c.logger.Info("smartctl version", "version", state.SmartctlVersion)
	}

	c.mu.Lock()
	c.state = state
	c.mu.Unlock()
	return nil
}

// Describe implements prometheus.Collector.
func (c *Collector) Describe(ch chan<- *prometheus.Desc) {
	ch <- readSuccessDesc
	ch <- lastCompletedDesc
	ch <- latestPassedDesc
}

// Collect implements prometheus.Collector: it exports the State of the last successful Run.
func (c *Collector) Collect(ch chan<- prometheus.Metric) {
	c.mu.RLock()
	state := c.state
	c.mu.RUnlock()

	// State is never mutated after Poll returns it, so it can be read without the lock.
	for name, d := range state.Devices {
		ch <- prometheus.MustNewConstMetric(readSuccessDesc, prometheus.GaugeValue, boolValue(d.ReadSuccess), name)
		for kind, r := range d.Log {
			if r.Completed {
				ch <- prometheus.MustNewConstMetric(lastCompletedDesc, prometheus.GaugeValue, float64(r.LastCompletedHours), name, kind)
			}
			ch <- prometheus.MustNewConstMetric(latestPassedDesc, prometheus.GaugeValue, boolValue(r.LatestPassed), name, kind, r.LatestStatus)
		}
	}
}

func boolValue(b bool) float64 {
	if b {
		return 1
	}
	return 0
}
