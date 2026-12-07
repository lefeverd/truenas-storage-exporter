package selftest

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// versionDirs lists testdata/smartctl-<version>/: real `smartctl --json -n standby,3 -l selftest`
// output per smartctl version, trimmed to the self-test log, with expected.json next to it
// (computed by the Python exporter this package replaces). Supporting a new smartctl version
// means adding a folder.
func versionDirs(t *testing.T) []string {
	t.Helper()
	dirs, err := filepath.Glob("testdata/smartctl-*")
	require.NoError(t, err)
	require.NotEmpty(t, dirs)
	return dirs
}

type expectedType struct {
	LastCompletedHours *int64 `json:"last_completed_hours"`
	LatestPassed       bool   `json:"latest_passed"`
	LatestStatus       string `json:"latest_status"`
}

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	require.NoError(t, err)
	return b
}

func TestParse_RealOutputOfEverySmartctlVersion(t *testing.T) {
	for _, dir := range versionDirs(t) {
		var expected map[string]map[string]expectedType
		require.NoError(t, json.Unmarshal(readFile(t, filepath.Join(dir, "expected.json")), &expected))

		for device, types := range expected {
			t.Run(filepath.Base(dir)+"/"+device, func(t *testing.T) {
				log, err := Parse(readFile(t, filepath.Join(dir, device+".json")))
				require.NoError(t, err)

				require.Len(t, log, len(types))
				for kind, want := range types {
					got, ok := log[kind]
					require.True(t, ok, "missing type %q", kind)
					require.NotNil(t, want.LastCompletedHours)
					assert.Equal(t, TypeResult{
						Completed:          true,
						LastCompletedHours: *want.LastCompletedHours,
						LatestPassed:       want.LatestPassed,
						LatestStatus:       want.LatestStatus,
					}, got)
				}
			})
		}
	}
}

func ataEntry(typ, status int, statusString string, hours int64) map[string]any {
	return map[string]any{
		"type":           map[string]any{"value": typ},
		"status":         map[string]any{"value": status, "string": statusString},
		"lifetime_hours": hours,
	}
}

// ataLog builds an ATA self-test log document, entries newest first (smartctl's order).
func ataLog(t *testing.T, entries ...map[string]any) []byte {
	t.Helper()
	b, err := json.Marshal(map[string]any{
		"ata_smart_self_test_log": map[string]any{"standard": map[string]any{"table": entries}},
	})
	require.NoError(t, err)
	return b
}

func TestParse_LatestEntryReportedEvenWhenItDidNotComplete(t *testing.T) {
	log, err := Parse(ataLog(t,
		ataEntry(1, 0x10, "Aborted by host", 500),
		ataEntry(1, 0, "Completed without error", 400),
	))

	require.NoError(t, err)
	assert.Equal(t, TypeResult{Completed: true, LastCompletedHours: 400, LatestPassed: false, LatestStatus: "Aborted by host"}, log["short"])
}

func TestParse_NoCompletedTestOfAType(t *testing.T) {
	log, err := Parse(ataLog(t, ataEntry(2, 0x70, "Completed: read failure", 500)))

	require.NoError(t, err)
	assert.Equal(t, TypeResult{Completed: false, LatestPassed: false, LatestStatus: "Completed: read failure"}, log["long"])
}

func TestParse_TestInProgressIsIgnored(t *testing.T) {
	log, err := Parse(ataLog(t,
		// status.value is the whole status byte: 0xF3 = in progress, 30% remaining.
		ataEntry(2, 0xF3, "Self-test routine in progress", 600),
		ataEntry(2, 0, "Completed without error", 400),
	))

	require.NoError(t, err)
	assert.Equal(t, TypeResult{Completed: true, LastCompletedHours: 400, LatestPassed: true, LatestStatus: "Completed without error"}, log["long"])
}

func TestParse_OtherTestTypesAreIgnored(t *testing.T) {
	log, err := Parse(ataLog(t,
		ataEntry(3, 0, "Completed without error", 600), // conveyance
		ataEntry(4, 0, "Completed without error", 500), // selective
	))

	require.NoError(t, err)
	assert.Empty(t, log)
}

func TestParse_EmptyLogsAreValid(t *testing.T) {
	for name, doc := range map[string]string{
		"ata":  `{"ata_smart_self_test_log": {"standard": {"revision": 1, "count": 0}}}`,
		"nvme": `{"nvme_self_test_log": {"current_self_test_operation": {"value": 0}}}`,
	} {
		t.Run(name, func(t *testing.T) {
			log, err := Parse([]byte(doc))

			require.NoError(t, err)
			assert.Empty(t, log)
		})
	}
}

func TestParse_NoSelfTestLogIsAnError(t *testing.T) {
	for name, doc := range map[string]string{
		"smartctl error": `{"smartctl": {"exit_status": 2}}`,
		"empty output":   ``,
		"not json":       `smartctl: command not found`,
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Parse([]byte(doc))

			assert.Error(t, err)
		})
	}
}
