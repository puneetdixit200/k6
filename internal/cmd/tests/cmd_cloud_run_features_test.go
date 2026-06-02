package tests

import (
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.k6.io/k6/v2/internal/cloudapi/v6/v6test"
	"go.k6.io/k6/v2/internal/cmd"
	"go.k6.io/k6/v2/internal/lib/testutils"
	"go.k6.io/k6/v2/lib/fsext"
)

// uploadAndCaptureArchiveEnv runs `k6 cloud run` with the given args and returns
// the env bag of the uploaded archive.
func uploadAndCaptureArchiveEnv(t *testing.T, cmdArgs []string) map[string]string {
	t.Helper()

	ts := NewGlobalTestState(t)

	var (
		mu          sync.Mutex
		archiveEnv  map[string]string
		wasUploaded bool
	)
	inspectArchive := func(req *http.Request) {
		file, _, err := req.FormFile("script")
		require.NoError(t, err)
		data, err := io.ReadAll(file)
		require.NoError(t, err)

		tmpPath := filepath.Join(ts.Cwd, "archive_to_cloud.tar")
		require.NoError(t, fsext.WriteFile(ts.FS, tmpPath, data, 0o644))
		require.NoError(t, testutils.Untar(t, ts.FS, tmpPath, "tmp/"))

		metadataRaw, err := fsext.ReadFile(ts.FS, "tmp/metadata.json")
		require.NoError(t, err)

		metadata := struct {
			Env map[string]string `json:"env"`
		}{}
		require.NoError(t, json.Unmarshal(metadataRaw, &metadata))

		mu.Lock()
		archiveEnv = metadata.Env
		wasUploaded = true
		mu.Unlock()
	}

	srv := v6test.NewServer(t, v6test.Config{InspectArchive: inspectArchive})

	script := `
export const options = {
  cloud: { name: 'feature flags', projectID: 124 },
};
export default function () {};`
	require.NoError(t, fsext.WriteFile(ts.FS, filepath.Join(ts.Cwd, "test.js"), []byte(script), 0o644))

	ts.CmdArgs = cmdArgs
	ts.Env["K6_SHOW_CLOUD_LOGS"] = "false"
	ts.Env["K6_CLOUD_HOST_V6"] = srv.URL
	ts.Env["K6_CLOUD_TOKEN"] = "foo"
	ts.Env["K6_CLOUD_STACK_ID"] = "1"

	cmd.ExecuteWithGlobalState(ts.GlobalState)

	mu.Lock()
	defer mu.Unlock()
	require.True(t, wasUploaded, "cloud upload must have happened")
	return archiveEnv
}

// The initiating CLI resolves the activation set locally from the --features
// surface and conveys it to distributed workers by setting K6_FEATURES in the
// uploaded archive's env bag.
func TestCloudRunPropagatesFeatureFlags(t *testing.T) {
	t.Parallel()

	archiveEnv := uploadAndCaptureArchiveEnv(t,
		[]string{"k6", "cloud", "run", "--features", "native-histograms", "test.js"})

	assert.Equal(t, "native-histograms", archiveEnv["K6_FEATURES"])
}

// An explicit local clear must override a K6_FEATURES that entered the archive
// env via -e passthrough, so workers resolve the same empty set as the initiator.
func TestCloudRunClearsInheritedFeatureFlags(t *testing.T) {
	t.Parallel()

	archiveEnv := uploadAndCaptureArchiveEnv(t,
		[]string{"k6", "cloud", "run", "-e", "K6_FEATURES=native-histograms", "--features", "", "test.js"})

	_, ok := archiveEnv["K6_FEATURES"]
	assert.False(t, ok, "explicit clear must drop the inherited K6_FEATURES")
}
