// Package exporter runs collectors in the background, each on its own schedule, and exports
// whether their last run succeeded and when they last did. Scrapes never trigger a run: they
// serve each collector's last good result.
package exporter

import (
	"context"
	"log/slog"
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

// Collector gathers one data source. Run refreshes its data; as a prometheus.Collector it
// exports the data of its last successful Run, so a failed Run keeps the previous data served.
type Collector interface {
	prometheus.Collector
	// Name is the value of the collector label in the exporter's own metrics.
	Name() string
	Run(ctx context.Context) error
}

// Exporter runs collectors and exports the outcome of their runs.
type Exporter struct {
	reg         prometheus.Registerer
	logger      *slog.Logger
	now         func() time.Time
	success     *prometheus.GaugeVec
	lastSuccess *prometheus.GaugeVec
}

// New registers the exporter's own metrics with reg. now is the clock (time.Now in production).
func New(reg prometheus.Registerer, logger *slog.Logger, now func() time.Time) *Exporter {
	e := &Exporter{
		reg:    reg,
		logger: logger,
		now:    now,
		success: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "truenas_storage_exporter_collector_success",
			Help: "Whether the collector's last run succeeded.",
		}, []string{"collector"}),
		lastSuccess: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "truenas_storage_exporter_collector_last_success_timestamp_seconds",
			Help: "Unix time of the collector's last successful run (0 if none yet).",
		}, []string{"collector"}),
	}
	reg.MustRegister(e.success, e.lastSuccess)
	return e
}

// Add registers c. Until its first successful run, c reads as failed with a last success at 0,
// so staleness alerts need no special case for a fresh start.
func (e *Exporter) Add(c Collector) error {
	if err := e.reg.Register(c); err != nil {
		return err
	}
	e.success.WithLabelValues(c.Name()).Set(0)
	e.lastSuccess.WithLabelValues(c.Name()).Set(0)
	return nil
}

// RunOnce runs c and records the outcome.
func (e *Exporter) RunOnce(ctx context.Context, c Collector) {
	start := e.now()
	if err := c.Run(ctx); err != nil {
		e.logger.Error("collector run failed, serving its previous data", "collector", c.Name(), "err", err)
		e.success.WithLabelValues(c.Name()).Set(0)
		return
	}
	end := e.now()
	e.logger.Debug("collector run succeeded", "collector", c.Name(), "duration", end.Sub(start))
	e.success.WithLabelValues(c.Name()).Set(1)
	e.lastSuccess.WithLabelValues(c.Name()).Set(float64(end.UnixNano()) / 1e9)
}

// Loop runs c right away, then every interval until ctx is done. A run longer than interval
// delays the next one instead of overlapping it.
func (e *Exporter) Loop(ctx context.Context, c Collector, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		e.RunOnce(ctx, c)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
