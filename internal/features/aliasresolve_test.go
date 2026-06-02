package features_test

import (
	"testing"

	"github.com/sirupsen/logrus"
	logtest "github.com/sirupsen/logrus/hooks/test"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.k6.io/k6/v2/internal/features"
)

// When the env surface wins resolution, an activated Phase-1 honored alias emits
// the dual log: the alias-side WARN plus the canonical-side lifecycle log.
func TestRegistryResolveLegacyAliasDualLogWhenEnvWins(t *testing.T) {
	t.Parallel()

	reg := newRegistryWithDefaultAliases(t)
	env := reg.ResolveEnvSurface("", false, map[string]string{
		nativeHistogramsAliasEnv: "true",
	}, discardLogger())

	logger, hook := logtest.NewNullLogger()
	reg.Resolve(features.SurfaceInput{}, env, features.SurfaceInput{}, logger)

	assert.True(t, reg.Flags().NativeHistograms)
	assert.Equal(t, []string{"native-histograms"}, reg.ActivationSet())

	warn := entryByLevel(t, hook, logrus.WarnLevel)
	assert.Equal(t, "native-histograms", warn.Data["feature"])
	assert.Equal(t, nativeHistogramsAliasEnv, warn.Data["env"])
	assert.Equal(t, "env_legacy_alias", warn.Data["source"])
	assert.Equal(t, "deprecated_alias", warn.Data["lifecycle"])

	info := entryByLevel(t, hook, logrus.InfoLevel)
	assert.Equal(t, "native-histograms", info.Data["feature"])
	assert.Equal(t, "experimental", info.Data["lifecycle"])
}

// When a higher-priority surface wins, the env surface (including its aliases)
// is discarded, so the alias-side WARN MUST NOT fire.
func TestRegistryResolveLegacyAliasSuppressedWhenCLIWins(t *testing.T) {
	t.Parallel()

	reg := newRegistryWithDefaultAliases(t)
	env := reg.ResolveEnvSurface("", false, map[string]string{
		nativeHistogramsAliasEnv: "true",
	}, discardLogger())

	logger, hook := logtest.NewNullLogger()
	reg.Resolve(
		features.SurfaceInput{Values: []string{"native-histograms"}, Supplied: true},
		env,
		features.SurfaceInput{},
		logger,
	)

	for _, e := range hook.AllEntries() {
		assert.NotEqual(t, "env_legacy_alias", e.Data["source"],
			"alias WARN must not fire when CLI wins")
		assert.NotEqual(t, "deprecated_alias", e.Data["lifecycle"])
	}
}

// A Phase-1 honored alias whose canonical has been removed from the registry
// (maintainer has not yet tombstoned it) emits the alias WARN and an Unknown
// ERROR sourced as env_legacy_alias, then continues.
func TestRegistryResolveDanglingAliasCanonical(t *testing.T) {
	t.Parallel()

	reg := newRegistry(t)
	require.NoError(t, reg.RegisterAlias(features.Alias{
		EnvVar:    "K6_GONE_FEATURE",
		Canonical: "gone-feature",
		Phase:     features.Honored,
	}))

	env := reg.ResolveEnvSurface("", false, map[string]string{
		"K6_GONE_FEATURE": "true",
	}, discardLogger())
	require.True(t, env.Supplied)
	require.Equal(t, []string{"gone-feature"}, env.Values)

	logger, hook := logtest.NewNullLogger()
	reg.Resolve(features.SurfaceInput{}, env, features.SurfaceInput{}, logger)

	assert.NotContains(t, reg.ActivationSet(), "gone-feature")

	warn := entryByLevel(t, hook, logrus.WarnLevel)
	assert.Equal(t, "gone-feature", warn.Data["feature"])
	assert.Equal(t, "K6_GONE_FEATURE", warn.Data["env"])
	assert.Equal(t, "env_legacy_alias", warn.Data["source"])
	assert.Equal(t, "deprecated_alias", warn.Data["lifecycle"])

	errEntry := entryByLevel(t, hook, logrus.ErrorLevel)
	assert.Equal(t, "gone-feature", errEntry.Data["feature"])
	assert.Equal(t, "unknown", errEntry.Data["outcome"])
	assert.Equal(t, "env_legacy_alias", errEntry.Data["source"])
}

// Phase 3 (Removed) aliases are silently ignored: no contribution, surface not
// supplied, no log.
func TestRegistryResolveEnvAliasesRemovedSilent(t *testing.T) {
	t.Parallel()

	for _, value := range []string{"true", "false", ""} {
		t.Run("value="+value, func(t *testing.T) {
			t.Parallel()

			reg := newRegistry(t)
			require.NoError(t, reg.RegisterAlias(features.Alias{
				EnvVar:    "K6_REMOVED_ALIAS",
				Canonical: "native-histograms",
				Phase:     features.Removed,
			}))

			env := map[string]string{"K6_REMOVED_ALIAS": value}

			logger, hook := logtest.NewNullLogger()
			names, supplied, aliasOf := reg.ResolveEnvAliases(env, logger)

			assert.Empty(t, names)
			assert.False(t, supplied)
			assert.Empty(t, aliasOf)
			assert.Empty(t, hook.AllEntries())

			logger, hook = logtest.NewNullLogger()
			surface := reg.ResolveEnvSurface("", false, env, logger)

			assert.Empty(t, surface.Values)
			assert.False(t, surface.Supplied)
			assert.Empty(t, hook.AllEntries())
		})
	}
}

func discardLogger() logrus.FieldLogger {
	logger, _ := logtest.NewNullLogger()
	return logger
}

func entryByLevel(t *testing.T, hook *logtest.Hook, level logrus.Level) *logrus.Entry {
	t.Helper()

	var found *logrus.Entry
	for _, e := range hook.AllEntries() {
		if e.Level == level {
			require.Nil(t, found, "more than one %s entry", level)
			found = e
		}
	}
	require.NotNil(t, found, "no %s entry found", level)
	return found
}
