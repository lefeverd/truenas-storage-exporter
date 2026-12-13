package zfs

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/require"
)

// fakeRunner returns a fixed reply, and checks it was run with the arguments the parser expects.
type fakeRunner struct {
	t        *testing.T
	wantArgs []string
	status   int
	stdout   string
	err      error
}

func (f *fakeRunner) Run(_ context.Context, args ...string) (int, []byte, error) {
	require.Equal(f.t, f.wantArgs, args)
	return f.status, []byte(f.stdout), f.err
}

func newCollector(t *testing.T, zpool, zfs string) (*Collector, *fakeRunner, *fakeRunner, *prometheus.Registry) {
	t.Helper()
	zpoolRunner := &fakeRunner{t: t, wantArgs: PoolArgs, stdout: zpool}
	zfsRunner := &fakeRunner{t: t, wantArgs: DatasetArgs, stdout: zfs}
	c := NewCollector(zpoolRunner, zfsRunner, slog.New(slog.NewTextHandler(io.Discard, nil)))
	reg := prometheus.NewPedanticRegistry()
	require.NoError(t, reg.Register(c))
	return c, zpoolRunner, zfsRunner, reg
}

func TestCollector_ExportsPoolsAndDatasets(t *testing.T) {
	c, _, _, reg := newCollector(t,
		"tank\t1000\t400\t600\t12\nbroken\t-\t-\t-\t-\n",
		"tank\tfilesystem\t400\t560\t1\t0\t399\t0\t0\n"+
			"tank/data\tfilesystem\t300\t200\t250\t50\t0\t500\t0\n"+
			"tank/own\tfilesystem\t40\t60\t40\t0\t0\t0\t100\n"+
			"tank/vm\tvolume\t59\t600\t20\t9\t0\t-\t-\n")

	require.NoError(t, c.Run(context.Background()))

	require.NoError(t, testutil.GatherAndCompare(reg, strings.NewReader(`
# HELP zfs_pool_size_bytes Size of the pool (zpool list SIZE).
# TYPE zfs_pool_size_bytes gauge
zfs_pool_size_bytes{pool="tank"} 1000
# HELP zfs_pool_allocated_bytes Space allocated in the pool (zpool list ALLOC).
# TYPE zfs_pool_allocated_bytes gauge
zfs_pool_allocated_bytes{pool="tank"} 400
# HELP zfs_pool_free_bytes Space free in the pool (zpool list FREE).
# TYPE zfs_pool_free_bytes gauge
zfs_pool_free_bytes{pool="tank"} 600
# HELP zfs_pool_fragmentation_ratio Fragmentation of the pool's free space, from 0 to 1 (zpool list FRAG).
# TYPE zfs_pool_fragmentation_ratio gauge
zfs_pool_fragmentation_ratio{pool="tank"} 0.12
# HELP zfs_dataset_used_bytes Space used by the dataset, its snapshots and its children (zfs used).
# TYPE zfs_dataset_used_bytes gauge
zfs_dataset_used_bytes{dataset="tank",pool="tank",type="filesystem"} 400
zfs_dataset_used_bytes{dataset="tank/data",pool="tank",type="filesystem"} 300
zfs_dataset_used_bytes{dataset="tank/own",pool="tank",type="filesystem"} 40
zfs_dataset_used_bytes{dataset="tank/vm",pool="tank",type="volume"} 59
# HELP zfs_dataset_available_bytes Space available to the dataset (zfs avail).
# TYPE zfs_dataset_available_bytes gauge
zfs_dataset_available_bytes{dataset="tank",pool="tank",type="filesystem"} 560
zfs_dataset_available_bytes{dataset="tank/data",pool="tank",type="filesystem"} 200
zfs_dataset_available_bytes{dataset="tank/own",pool="tank",type="filesystem"} 60
zfs_dataset_available_bytes{dataset="tank/vm",pool="tank",type="volume"} 600
# HELP zfs_dataset_referenced_bytes Data the dataset itself references (zfs refer).
# TYPE zfs_dataset_referenced_bytes gauge
zfs_dataset_referenced_bytes{dataset="tank",pool="tank",type="filesystem"} 1
zfs_dataset_referenced_bytes{dataset="tank/data",pool="tank",type="filesystem"} 250
zfs_dataset_referenced_bytes{dataset="tank/own",pool="tank",type="filesystem"} 40
zfs_dataset_referenced_bytes{dataset="tank/vm",pool="tank",type="volume"} 20
# HELP zfs_dataset_used_by_snapshots_bytes Space used by the dataset's snapshots (zfs usedbysnapshots).
# TYPE zfs_dataset_used_by_snapshots_bytes gauge
zfs_dataset_used_by_snapshots_bytes{dataset="tank",pool="tank",type="filesystem"} 0
zfs_dataset_used_by_snapshots_bytes{dataset="tank/data",pool="tank",type="filesystem"} 50
zfs_dataset_used_by_snapshots_bytes{dataset="tank/own",pool="tank",type="filesystem"} 0
zfs_dataset_used_by_snapshots_bytes{dataset="tank/vm",pool="tank",type="volume"} 9
# HELP zfs_dataset_used_by_children_bytes Space used by the dataset's children (zfs usedbychildren).
# TYPE zfs_dataset_used_by_children_bytes gauge
zfs_dataset_used_by_children_bytes{dataset="tank",pool="tank",type="filesystem"} 399
zfs_dataset_used_by_children_bytes{dataset="tank/data",pool="tank",type="filesystem"} 0
zfs_dataset_used_by_children_bytes{dataset="tank/own",pool="tank",type="filesystem"} 0
zfs_dataset_used_by_children_bytes{dataset="tank/vm",pool="tank",type="volume"} 0
# HELP zfs_dataset_quota_bytes Quota on the dataset, its snapshots and its children (zfs quota). Absent if none is set.
# TYPE zfs_dataset_quota_bytes gauge
zfs_dataset_quota_bytes{dataset="tank/data",pool="tank",type="filesystem"} 500
# HELP zfs_dataset_refquota_bytes Quota on the data the dataset itself references (zfs refquota). Absent if none is set.
# TYPE zfs_dataset_refquota_bytes gauge
zfs_dataset_refquota_bytes{dataset="tank/own",pool="tank",type="filesystem"} 100
`)))
}

func TestCollector_FailedRunKeepsServingThePreviousState(t *testing.T) {
	c, zpool, zfs, reg := newCollector(t, "tank\t1000\t400\t600\t12\n", "tank\tfilesystem\t400\t560\t1\t0\t399\t0\t0\n")
	require.NoError(t, c.Run(context.Background()))
	before, err := testutil.GatherAndCount(reg)
	require.NoError(t, err)
	require.Equal(t, 9, before) // 4 pool + 5 dataset series

	for name, fail := range map[string]func(){
		"zpool exits non-zero": func() { zpool.status = 1 },
		"zfs can't run":        func() { zfs.err = errors.New("timeout") },
		"zfs output malformed": func() { zfs.stdout = "tank\tfilesystem\n" },
		// The pools parsed fine, but a run never mixes new pools with old datasets.
		"pools change, zfs fails": func() { zpool.stdout = "other\t1\t1\t0\t0\n"; zfs.status = 2 },
	} {
		t.Run(name, func(t *testing.T) {
			*zpool = fakeRunner{t: t, wantArgs: PoolArgs, stdout: "tank\t1000\t400\t600\t12\n"}
			*zfs = fakeRunner{t: t, wantArgs: DatasetArgs, stdout: "tank\tfilesystem\t400\t560\t1\t0\t399\t0\t0\n"}
			fail()

			require.Error(t, c.Run(context.Background()))

			require.NoError(t, testutil.GatherAndCompare(reg, strings.NewReader(`
# HELP zfs_pool_size_bytes Size of the pool (zpool list SIZE).
# TYPE zfs_pool_size_bytes gauge
zfs_pool_size_bytes{pool="tank"} 1000
`), "zfs_pool_size_bytes"))
			after, err := testutil.GatherAndCount(reg)
			require.NoError(t, err)
			require.Equal(t, before, after)
		})
	}
}

func TestCollector_DroppedDatasetsDisappear(t *testing.T) {
	c, _, zfs, reg := newCollector(t, "", "tank\tfilesystem\t1\t1\t1\t0\t0\t0\t0\ntank/gone\tfilesystem\t1\t1\t1\t0\t0\t0\t0\n")
	require.NoError(t, c.Run(context.Background()))

	zfs.stdout = "tank\tfilesystem\t1\t1\t1\t0\t0\t0\t0\n"
	require.NoError(t, c.Run(context.Background()))

	n, err := testutil.GatherAndCount(reg)
	require.NoError(t, err)
	require.Equal(t, 5, n)
}

func TestCollector_ExportsNothingBeforeTheFirstRun(t *testing.T) {
	_, _, _, reg := newCollector(t, "", "")

	n, err := testutil.GatherAndCount(reg)

	require.NoError(t, err)
	require.Zero(t, n)
}
