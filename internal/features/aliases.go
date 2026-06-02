package features

import (
	"fmt"
	"strconv"

	"github.com/sirupsen/logrus"
)

// AliasPhase represents the migration stage of a legacy env var alias.
type AliasPhase int

const (
	// Honored means the alias env var is still accepted with a deprecation warning.
	Honored AliasPhase = iota
	// Tombstoned means the alias is recognized but rejected with an error.
	Tombstoned
	// Removed means the alias is silently ignored.
	Removed
)

// Alias maps a legacy environment variable to a canonical feature flag name.
type Alias struct {
	EnvVar    string
	Canonical string
	Phase     AliasPhase
}

// DefaultAliases returns the built-in alias definitions.
func DefaultAliases() []Alias {
	return []Alias{
		{
			EnvVar:    "K6_PROMETHEUS_RW_TREND_AS_NATIVE_HISTOGRAM",
			Canonical: "native-histograms",
			Phase:     Honored,
		},
	}
}

// RegisterAlias adds a legacy env var alias to the registry. The canonical name
// is validated for kebab-case shape but need not currently exist in the
// registry: an alias whose canonical was removed must still register so the
// runtime can surface it as Unknown rather than aborting startup.
func (r *Registry) RegisterAlias(alias Alias) error {
	if !kebabRe.MatchString(alias.Canonical) {
		return fmt.Errorf("alias %s: canonical name %q is not valid kebab-case", alias.EnvVar, alias.Canonical)
	}
	for _, a := range r.aliases {
		if a.EnvVar == alias.EnvVar {
			return fmt.Errorf("alias %s: already registered", alias.EnvVar)
		}
	}
	r.aliases = append(r.aliases, alias)
	return nil
}

// ResolveEnvAliases checks registered aliases against the provided env map. It
// returns the canonical names to activate, whether the env surface was marked
// as supplied by any honored alias, and a name->env-var provenance map. The
// honored-alias deprecation WARN is intentionally NOT emitted here: it is
// deferred to Resolve so it fires only when the env surface wins (per the
// activation-coupled dual-emission rule). The tombstone ERROR is emitted here
// because it is observation-triggered, independent of winner-takes-all.
func (r *Registry) ResolveEnvAliases(
	env map[string]string, logger logrus.FieldLogger,
) (names []string, supplied bool, aliasOf map[string]string) {
	aliasOf = make(map[string]string)
	for _, a := range r.aliases {
		val, set := env[a.EnvVar]
		if !set {
			continue
		}

		switch a.Phase {
		case Honored:
			// strconv.ParseBool semantics: truthy activates; everything else
			// (falsy or unparseable) is ignored with no log, per spec.
			if b, err := strconv.ParseBool(val); err != nil || !b {
				continue
			}
			names = append(names, a.Canonical)
			aliasOf[a.Canonical] = a.EnvVar
			supplied = true

		case Tombstoned:
			logger.WithFields(logrus.Fields{
				"env":     a.EnvVar,
				"source":  "env_tombstoned_alias",
				"outcome": "unknown",
			}).Error("Legacy env var is no longer supported, use --features or K6_FEATURES instead")

		case Removed:
			// Silently ignored.
		}
	}

	return names, supplied, aliasOf
}

// ResolveEnvSurface builds a SurfaceInput for the env surface by combining
// the K6_FEATURES variable with any legacy alias env vars.
func (r *Registry) ResolveEnvSurface(
	k6Features string,
	k6FeaturesSet bool,
	osEnv map[string]string,
	logger logrus.FieldLogger,
) SurfaceInput {
	aliasNames, aliasSupplied, aliasOf := r.ResolveEnvAliases(osEnv, logger)

	var featureNames []string
	if k6FeaturesSet {
		featureNames = ParseInput(k6Features)
	}

	// Union alias names with K6_FEATURES names.
	seen := make(map[string]struct{}, len(aliasNames)+len(featureNames))
	var values []string
	for _, n := range aliasNames {
		if _, ok := seen[n]; !ok {
			seen[n] = struct{}{}
			values = append(values, n)
		}
	}
	for _, n := range featureNames {
		if _, ok := seen[n]; !ok {
			seen[n] = struct{}{}
			values = append(values, n)
		}
	}

	return SurfaceInput{
		Values:   values,
		Supplied: k6FeaturesSet || aliasSupplied,
		aliasOf:  aliasOf,
	}
}
