package features

import (
	"sort"
	"strings"

	"github.com/sirupsen/logrus"
)

// SurfaceInput represents one configuration surface (CLI, env, JSON).
type SurfaceInput struct {
	Values   []string // comma-split, trimmed feature names
	Supplied bool     // whether the surface was supplied at all
	// aliasOf maps a value to the legacy env var that contributed it. Set only
	// for the env surface, by ResolveEnvSurface. It carries alias provenance so
	// the deprecation WARN and env_legacy_alias source can be emitted at
	// resolution time, but only if this surface wins.
	aliasOf map[string]string
}

// ParseInput splits a raw comma-separated string into trimmed, non-empty names.
func ParseInput(raw string) []string {
	var out []string
	for s := range strings.SplitSeq(raw, ",") {
		s = strings.TrimSpace(s)
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

// Resolve picks the highest-priority supplied surface and activates flags.
// Priority: CLI > env > JSON.
func (r *Registry) Resolve(cli, env, json SurfaceInput, logger logrus.FieldLogger) []string {
	var winner SurfaceInput
	var source string

	switch {
	case cli.Supplied:
		winner, source = cli, "cli"
	case env.Supplied:
		winner, source = env, "env"
	case json.Supplied:
		winner, source = json, "json"
	default:
		// No surface supplied — only force GA flags.
		r.forceGA()
		return nil
	}

	activated := make(map[string]struct{})

	for _, name := range parseValues(winner.Values) {
		// A name contributed by a legacy alias on the winning env surface
		// reports source=env_legacy_alias and emits the deprecation WARN now
		// that env has actually won resolution. The WARN fires whether the
		// canonical then resolves Recognized or dangling-Unknown.
		nameSource := source
		if envVar, viaAlias := winner.aliasOf[name]; viaAlias {
			nameSource = "env_legacy_alias"
			logger.WithFields(logrus.Fields{
				"feature":   name,
				"env":       envVar,
				"source":    "env_legacy_alias",
				"lifecycle": "deprecated_alias",
			}).Warn("Legacy env var detected, use --features or K6_FEATURES instead")
		}

		// A non-conforming runtime name is treated as Unknown (spec): the
		// registry only holds validated kebab-case names, so an invalid input
		// can never match and falls through to the Unknown path below.
		idx, known := r.byName[name]
		if !known {
			logger.WithFields(logrus.Fields{
				"feature": name,
				"outcome": "unknown",
				"source":  nameSource,
			}).Error("Unknown feature flag")
			continue
		}

		activated[name] = struct{}{}

		switch r.metadata[idx].Lifecycle {
		case Experimental:
			logger.WithFields(logrus.Fields{
				"feature":   name,
				"lifecycle": "experimental",
			}).Info("Experimental feature enabled")
		case GA:
			logger.WithFields(logrus.Fields{
				"feature":   name,
				"lifecycle": "ga",
			}).Info("Feature is now available by default, please remove this flag")
		case Deprecated:
			logger.WithFields(logrus.Fields{
				"feature":   name,
				"lifecycle": "deprecated",
			}).Warn("Deprecated feature enabled")
		}
	}

	// Set activated fields on the Flags struct.
	r.setFields(activated)

	// Force all GA fields true regardless of activation.
	r.forceGA()

	// Build sorted activation set.
	r.activated = sortedKeys(activated)

	return r.ActivationSet()
}

// parseValues splits and trims comma-separated values, dropping empties.
func parseValues(vals []string) []string {
	out := make([]string, 0, len(vals))
	for _, v := range vals {
		out = append(out, ParseInput(v)...)
	}
	return out
}

func (r *Registry) setFields(names map[string]struct{}) {
	for name := range names {
		r.target.FieldByName(r.metadata[r.byName[name]].Field).SetBool(true)
	}
}

func (r *Registry) forceGA() {
	for _, meta := range r.metadata {
		if meta.Lifecycle == GA {
			r.target.FieldByName(meta.Field).SetBool(true)
		}
	}
}

func sortedKeys(m map[string]struct{}) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
