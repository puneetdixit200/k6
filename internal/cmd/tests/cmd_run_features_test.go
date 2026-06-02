package tests

import (
	"path/filepath"
	"testing"

	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.k6.io/k6/v2/internal/cmd"
	"go.k6.io/k6/v2/lib/fsext"
)

const featuresRunScript = `
	export const options = {
		scenarios: {
			s: { executor: 'per-vu-iterations', vus: 1, iterations: 1 },
		},
	};
	export default function () {}
`

// End-to-end coverage of the feature-flag run path: CLI surface resolution,
// per-sample metric tags (runner RunTags), usage telemetry, and the lifecycle
// log, all driven through a real `k6 run`.
func TestRunWithFeatureFlag(t *testing.T) {
	t.Parallel()

	ts := getSingleFileTestState(t, featuresRunScript,
		[]string{"--out", "json=results.json", "--no-usage-report", "--features", "native-histograms"}, 0)
	cmd.ExecuteWithGlobalState(ts.GlobalState)

	jsonResults, err := fsext.ReadFile(ts.FS, "results.json")
	require.NoError(t, err)

	tagged := getSampleValues(t, jsonResults, "iterations",
		map[string]string{"k6_feature_native_histograms": "true"})
	assert.NotEmpty(t, tagged, "iterations samples must carry the feature tag")

	assert.Equal(t, []string{"native-histograms"}, ts.Usage.Map()["features"])

	var sawExperimentalInfo bool
	for _, e := range ts.LoggerHook.Drain() {
		if e.Level == logrus.InfoLevel &&
			e.Data["feature"] == "native-histograms" &&
			e.Data["lifecycle"] == "experimental" {
			sawExperimentalInfo = true
		}
	}
	assert.True(t, sawExperimentalInfo, "expected experimental lifecycle INFO")
}

// Without the flag, no feature tag is attached, telemetry reports no feature,
// and no lifecycle log is emitted.
func TestRunWithoutFeatureFlag(t *testing.T) {
	t.Parallel()

	ts := getSingleFileTestState(t, featuresRunScript,
		[]string{"--out", "json=results.json", "--no-usage-report"}, 0)
	cmd.ExecuteWithGlobalState(ts.GlobalState)

	jsonResults, err := fsext.ReadFile(ts.FS, "results.json")
	require.NoError(t, err)

	tagged := getSampleValues(t, jsonResults, "iterations",
		map[string]string{"k6_feature_native_histograms": "true"})
	assert.Empty(t, tagged, "no feature tag without activation")

	assert.Nil(t, ts.Usage.Map()["features"])

	for _, e := range ts.LoggerHook.Drain() {
		assert.NotEqual(t, "native-histograms", e.Data["feature"])
	}
}

// The legacy env var alias resolves through the env surface, activates the
// canonical feature, and emits the deprecation WARN end-to-end.
func TestRunWithLegacyAliasEnvVar(t *testing.T) {
	t.Parallel()

	ts := getSingleFileTestState(t, featuresRunScript,
		[]string{"--out", "json=results.json", "--no-usage-report"}, 0)
	ts.Env["K6_PROMETHEUS_RW_TREND_AS_NATIVE_HISTOGRAM"] = "true"
	cmd.ExecuteWithGlobalState(ts.GlobalState)

	jsonResults, err := fsext.ReadFile(ts.FS, "results.json")
	require.NoError(t, err)

	tagged := getSampleValues(t, jsonResults, "iterations",
		map[string]string{"k6_feature_native_histograms": "true"})
	assert.NotEmpty(t, tagged, "legacy alias must activate the canonical feature")

	assert.Equal(t, []string{"native-histograms"}, ts.Usage.Map()["features"])

	var sawAliasWarn bool
	for _, e := range ts.LoggerHook.Drain() {
		if e.Level == logrus.WarnLevel && e.Data["source"] == "env_legacy_alias" {
			sawAliasWarn = true
		}
	}
	assert.True(t, sawAliasWarn, "expected legacy-alias deprecation WARN")
}

// A supplied higher-priority surface overrides the env surface entirely: an
// empty --features clears the activation set even when the legacy alias env var
// is set, so native-histograms stays off.
func TestRunEmptyCLIOverridesLegacyAlias(t *testing.T) {
	t.Parallel()

	ts := getSingleFileTestState(t, featuresRunScript,
		[]string{"--out", "json=results.json", "--no-usage-report", "--features", ""}, 0)
	ts.Env["K6_PROMETHEUS_RW_TREND_AS_NATIVE_HISTOGRAM"] = "true"
	cmd.ExecuteWithGlobalState(ts.GlobalState)

	jsonResults, err := fsext.ReadFile(ts.FS, "results.json")
	require.NoError(t, err)

	tagged := getSampleValues(t, jsonResults, "iterations",
		map[string]string{"k6_feature_native_histograms": "true"})
	assert.Empty(t, tagged, "empty CLI surface must override the legacy alias")
	assert.Nil(t, ts.Usage.Map()["features"])
}

const featuresOptionsScript = `
	export const options = {
		features: ['native-histograms'],
		scenarios: {
			s: { executor: 'per-vu-iterations', vus: 1, iterations: 1 },
		},
	};
	export default function () {}
`

// Feature flags set in the script options block are unsupported: a WARN with
// source=options is emitted, the key is ignored, and the run continues.
func TestRunWarnsOnOptionsFeatures(t *testing.T) {
	t.Parallel()

	ts := getSingleFileTestState(t, featuresOptionsScript,
		[]string{"--out", "json=results.json", "--no-usage-report"}, 0)
	cmd.ExecuteWithGlobalState(ts.GlobalState)

	var sawOptionsWarn bool
	for _, e := range ts.LoggerHook.Drain() {
		if e.Level == logrus.WarnLevel && e.Data["source"] == "options" {
			sawOptionsWarn = true
		}
	}
	assert.True(t, sawOptionsWarn, "expected options.features WARN with source=options")
	assert.Nil(t, ts.Usage.Map()["features"], "options.features must not activate anything")
}

// A feature flag activated through the JSON config file surface is honored.
func TestRunActivatesFeatureFromJSONConfig(t *testing.T) {
	t.Parallel()

	ts := getSingleFileTestState(t, featuresRunScript,
		[]string{"--out", "json=results.json", "--no-usage-report"}, 0)
	require.NoError(t, ts.FS.MkdirAll(filepath.Dir(ts.Flags.ConfigFilePath), 0o755))
	require.NoError(t, fsext.WriteFile(ts.FS, ts.Flags.ConfigFilePath,
		[]byte(`{"features":["native-histograms"]}`), 0o644))
	cmd.ExecuteWithGlobalState(ts.GlobalState)

	jsonResults, err := fsext.ReadFile(ts.FS, "results.json")
	require.NoError(t, err)

	tagged := getSampleValues(t, jsonResults, "iterations",
		map[string]string{"k6_feature_native_histograms": "true"})
	assert.NotEmpty(t, tagged, "JSON config features must activate the flag")
}
