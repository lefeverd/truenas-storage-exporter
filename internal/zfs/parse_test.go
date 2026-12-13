package zfs

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// testdata holds real `zpool list -Hp` / `zfs list -Hp` output from TrueNAS 24.10, with the
// user's dataset names replaced and the boot environments cut down to a few.
func readFixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	require.NoError(t, err)
	return b
}

func ptr(v float64) *float64 { return &v }

func TestParsePools_TrueNAS(t *testing.T) {
	pools, err := ParsePools(readFixture(t, "zpool.txt"))

	require.NoError(t, err)
	require.Equal(t, []Pool{
		{Name: "boot-pool", Size: ptr(481036337152), Allocated: ptr(22289485824), Free: ptr(458746851328), Fragmentation: ptr(0.14)},
		{Name: "main", Size: ptr(5995774345216), Allocated: ptr(3888564314112), Free: ptr(2107210031104), Fragmentation: ptr(0.26)},
		{Name: "ssd", Size: ptr(511101108224), Allocated: ptr(182500446208), Free: ptr(328600662016), Fragmentation: ptr(0.57)},
	}, pools)
}

func TestParsePools_DashMeansNoValue(t *testing.T) {
	pools, err := ParsePools([]byte("faulted\t-\t-\t-\t-\nfresh\t1000\t10\t990\t-\n"))

	require.NoError(t, err)
	require.Equal(t, []Pool{
		{Name: "faulted"},
		{Name: "fresh", Size: ptr(1000), Allocated: ptr(10), Free: ptr(990)},
	}, pools)
}

func TestParsePools_RejectsMalformedLines(t *testing.T) {
	for name, out := range map[string]string{
		"missing field":  "main\t1000\t10\t990\n",
		"not a number":   "main\t1000\t10\t990\t26%\n",
		"human-readable": "main\t5.45T\t3.54T\t1.92T\t26\n",
		"space not tab":  "main 1000 10 990 26\n",
		"negative":       "main\t1000\t10\t-990\t26\n",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := ParsePools([]byte(out))
			require.Error(t, err)
		})
	}
}

func TestParsePools_NoPools(t *testing.T) {
	pools, err := ParsePools(nil)

	require.NoError(t, err)
	require.Empty(t, pools)
}

func TestParseDatasets_TrueNAS(t *testing.T) {
	datasets, err := ParseDatasets(readFixture(t, "zfs.txt"))

	require.NoError(t, err)
	require.Len(t, datasets, 53)
	byName := map[string]Dataset{}
	for _, d := range datasets {
		byName[d.Name] = d
	}
	for _, want := range []Dataset{
		// A pool's root dataset: no quota (printed as 0).
		{Name: "main", Pool: "main", Type: "filesystem", Used: ptr(4019724656640), Available: ptr(1838905581568),
			Referenced: ptr(3819081728), UsedBySnapshots: ptr(0), UsedByChildren: ptr(4015905574912)},
		// A quota, whose data is all in children.
		{Name: "main/backups", Pool: "main", Type: "filesystem", Used: ptr(1355378946048), Available: ptr(843644309504),
			Referenced: ptr(122880), UsedBySnapshots: ptr(0), UsedByChildren: ptr(1355378823168), Quota: ptr(2199023255552)},
		// A deeply nested dataset.
		{Name: "boot-pool/ROOT/24.10.2.4/var/log", Pool: "boot-pool", Type: "filesystem", Used: ptr(1097728), Available: ptr(443850211328),
			Referenced: ptr(69025792), UsedBySnapshots: ptr(0), UsedByChildren: ptr(794624)},
		// A zvol: quota and refquota are `-`.
		{Name: "ssd/vms/vm-a", Pool: "ssd", Type: "volume", Used: ptr(301987102720), Available: ptr(312698449920),
			Referenced: ptr(65865068544), UsedBySnapshots: ptr(107519848448), UsedByChildren: ptr(0)},
	} {
		require.Equal(t, want, byName[want.Name], want.Name)
	}
}

func TestParseDatasets_Refquota(t *testing.T) {
	datasets, err := ParseDatasets([]byte("tank/a\tfilesystem\t10\t20\t10\t0\t0\t0\t100\n"))

	require.NoError(t, err)
	require.Equal(t, []Dataset{{Name: "tank/a", Pool: "tank", Type: "filesystem", Used: ptr(10), Available: ptr(20),
		Referenced: ptr(10), UsedBySnapshots: ptr(0), UsedByChildren: ptr(0), Refquota: ptr(100)}}, datasets)
}

func TestParseDatasets_RejectsMalformedLines(t *testing.T) {
	for name, out := range map[string]string{
		"missing field": "tank\tfilesystem\t10\t20\t10\t0\t0\t0\n",
		"not a number":  "tank\tfilesystem\t10\t20\t10\t0\t0\tnone\t0\n",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := ParseDatasets([]byte(out))
			require.Error(t, err)
		})
	}
}
