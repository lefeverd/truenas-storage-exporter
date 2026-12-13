package zfs

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"

	"github.com/prometheus/client_golang/prometheus"
)

// Runner runs one program (zpool or zfs) with args and returns its exit status and stdout. err
// is set only when the program couldn't run to completion (not found, timeout, killed).
type Runner interface {
	Run(ctx context.Context, args ...string) (exitStatus int, stdout []byte, err error)
}

var (
	poolLabels    = []string{"pool"}
	datasetLabels = []string{"pool", "dataset", "type"}

	poolSizeDesc = prometheus.NewDesc("zfs_pool_size_bytes",
		"Size of the pool (zpool list SIZE).", poolLabels, nil)
	poolAllocatedDesc = prometheus.NewDesc("zfs_pool_allocated_bytes",
		"Space allocated in the pool (zpool list ALLOC).", poolLabels, nil)
	poolFreeDesc = prometheus.NewDesc("zfs_pool_free_bytes",
		"Space free in the pool (zpool list FREE).", poolLabels, nil)
	poolFragmentationDesc = prometheus.NewDesc("zfs_pool_fragmentation_ratio",
		"Fragmentation of the pool's free space, from 0 to 1 (zpool list FRAG).", poolLabels, nil)

	datasetUsedDesc = prometheus.NewDesc("zfs_dataset_used_bytes",
		"Space used by the dataset, its snapshots and its children (zfs used).", datasetLabels, nil)
	datasetAvailableDesc = prometheus.NewDesc("zfs_dataset_available_bytes",
		"Space available to the dataset (zfs avail).", datasetLabels, nil)
	datasetReferencedDesc = prometheus.NewDesc("zfs_dataset_referenced_bytes",
		"Data the dataset itself references (zfs refer).", datasetLabels, nil)
	datasetUsedBySnapshotsDesc = prometheus.NewDesc("zfs_dataset_used_by_snapshots_bytes",
		"Space used by the dataset's snapshots (zfs usedbysnapshots).", datasetLabels, nil)
	datasetUsedByChildrenDesc = prometheus.NewDesc("zfs_dataset_used_by_children_bytes",
		"Space used by the dataset's children (zfs usedbychildren).", datasetLabels, nil)
	datasetQuotaDesc = prometheus.NewDesc("zfs_dataset_quota_bytes",
		"Quota on the dataset, its snapshots and its children (zfs quota). Absent if none is set.", datasetLabels, nil)
	datasetRefquotaDesc = prometheus.NewDesc("zfs_dataset_refquota_bytes",
		"Quota on the data the dataset itself references (zfs refquota). Absent if none is set.", datasetLabels, nil)
)

// State is the result of a successful Run.
type State struct {
	Pools    []Pool
	Datasets []Dataset
}

// Collector reads pool and dataset capacity on Run and exports the State of the last successful
// Run. Metrics are built from that snapshot on every scrape, so a destroyed dataset leaves no
// stale series behind.
type Collector struct {
	zpool  Runner
	zfs    Runner
	logger *slog.Logger

	mu    sync.RWMutex
	state State
}

// NewCollector returns a Collector that reads pools with zpool and datasets with zfs.
func NewCollector(zpool, zfs Runner, logger *slog.Logger) *Collector {
	return &Collector{zpool: zpool, zfs: zfs, logger: logger}
}

// Name identifies the collector in the exporter's own metrics.
func (c *Collector) Name() string { return "zfs" }

// Run reads pools and datasets. If either can't be read, the previous State keeps being served
// as a whole: a run never mixes new pools with old datasets.
func (c *Collector) Run(ctx context.Context) error {
	out, err := run(ctx, c.zpool, "zpool", PoolArgs)
	if err != nil {
		return err
	}
	pools, err := ParsePools(out)
	if err != nil {
		return fmt.Errorf("zpool list: %w", err)
	}
	out, err = run(ctx, c.zfs, "zfs", DatasetArgs)
	if err != nil {
		return err
	}
	datasets, err := ParseDatasets(out)
	if err != nil {
		return fmt.Errorf("zfs list: %w", err)
	}

	c.mu.Lock()
	c.state = State{Pools: pools, Datasets: datasets}
	c.mu.Unlock()
	return nil
}

// run runs r and treats a non-zero exit status as an error: unlike smartctl, zpool and zfs list
// have no partial-success statuses.
func run(ctx context.Context, r Runner, name string, args []string) ([]byte, error) {
	status, out, err := r.Run(ctx, args...)
	if err != nil {
		return nil, err
	}
	if status != 0 {
		return nil, fmt.Errorf("%s %s: exit status %d", name, strings.Join(args, " "), status)
	}
	return out, nil
}

// Describe implements prometheus.Collector.
func (c *Collector) Describe(ch chan<- *prometheus.Desc) {
	for _, d := range []*prometheus.Desc{
		poolSizeDesc, poolAllocatedDesc, poolFreeDesc, poolFragmentationDesc,
		datasetUsedDesc, datasetAvailableDesc, datasetReferencedDesc, datasetUsedBySnapshotsDesc,
		datasetUsedByChildrenDesc, datasetQuotaDesc, datasetRefquotaDesc,
	} {
		ch <- d
	}
}

// Collect implements prometheus.Collector: it exports the State of the last successful Run. A
// nil value (`-`, or no quota) gives no series.
func (c *Collector) Collect(ch chan<- prometheus.Metric) {
	c.mu.RLock()
	state := c.state
	c.mu.RUnlock()

	// State is never mutated after Run builds it, so it can be read without the lock.
	gauge := func(desc *prometheus.Desc, v *float64, labels ...string) {
		if v != nil {
			ch <- prometheus.MustNewConstMetric(desc, prometheus.GaugeValue, *v, labels...)
		}
	}
	for _, p := range state.Pools {
		gauge(poolSizeDesc, p.Size, p.Name)
		gauge(poolAllocatedDesc, p.Allocated, p.Name)
		gauge(poolFreeDesc, p.Free, p.Name)
		gauge(poolFragmentationDesc, p.Fragmentation, p.Name)
	}
	for _, d := range state.Datasets {
		labels := []string{d.Pool, d.Name, d.Type}
		gauge(datasetUsedDesc, d.Used, labels...)
		gauge(datasetAvailableDesc, d.Available, labels...)
		gauge(datasetReferencedDesc, d.Referenced, labels...)
		gauge(datasetUsedBySnapshotsDesc, d.UsedBySnapshots, labels...)
		gauge(datasetUsedByChildrenDesc, d.UsedByChildren, labels...)
		gauge(datasetQuotaDesc, d.Quota, labels...)
		gauge(datasetRefquotaDesc, d.Refquota, labels...)
	}
}
