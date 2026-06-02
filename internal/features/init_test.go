package features_test

import (
	"testing"

	"github.com/sirupsen/logrus"
	logtest "github.com/sirupsen/logrus/hooks/test"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.k6.io/k6/v2/internal/features"
)

// Init wires Bootstrap, default alias registration, env-surface building, and
// winner-takes-all resolution into a fresh per-run registry.
func TestInitEndToEnd(t *testing.T) {
	t.Parallel()

	t.Run("legacy alias activates and tags", func(t *testing.T) {
		t.Parallel()

		logger, hook := logtest.NewNullLogger()
		reg, err := features.Init(
			logger,
			features.SurfaceInput{},
			features.SurfaceInput{},
			map[string]string{"K6_PROMETHEUS_RW_TREND_AS_NATIVE_HISTOGRAM": "true"},
		)
		require.NoError(t, err)

		assert.Equal(t, []string{"native-histograms"}, reg.ActivationSet())
		assert.True(t, reg.Flags().NativeHistograms)
		assert.Equal(t, map[string]string{
			"k6_feature_native_histograms": "true",
		}, reg.TagsForActivation())

		var sawAliasWarn, sawExperimentalInfo bool
		for _, e := range hook.AllEntries() {
			if e.Level == logrus.WarnLevel && e.Data["source"] == "env_legacy_alias" {
				sawAliasWarn = true
			}
			if e.Level == logrus.InfoLevel && e.Data["lifecycle"] == "experimental" {
				sawExperimentalInfo = true
			}
		}
		assert.True(t, sawAliasWarn, "expected alias deprecation WARN")
		assert.True(t, sawExperimentalInfo, "expected experimental INFO")
	})

	t.Run("cli wins over env", func(t *testing.T) {
		t.Parallel()

		logger, _ := logtest.NewNullLogger()
		reg, err := features.Init(
			logger,
			features.SurfaceInput{Values: []string{"native-histograms"}, Supplied: true},
			features.SurfaceInput{},
			map[string]string{"K6_FEATURES": "not-a-flag"},
		)
		require.NoError(t, err)

		assert.Equal(t, []string{"native-histograms"}, reg.ActivationSet())
	})

	t.Run("no surface supplied activates nothing", func(t *testing.T) {
		t.Parallel()

		logger, _ := logtest.NewNullLogger()
		reg, err := features.Init(
			logger,
			features.SurfaceInput{},
			features.SurfaceInput{},
			map[string]string{},
		)
		require.NoError(t, err)

		assert.Empty(t, reg.ActivationSet())
		assert.False(t, reg.Flags().NativeHistograms)
	})
}
