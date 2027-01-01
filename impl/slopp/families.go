package slopp

import "strings"

// providedFamilies is the test-only hook for simulating a build that claims
// only a subset of the optional capability families and subfeatures. A nil
// map means the full reference build: every family in KnownCapabilities is
// provided. Tests set it (and restore it) through withFamilies; there is
// deliberately no user-facing CLI flag for it.
var providedFamilies map[string]bool

// claimProvides reports whether this build claims a family or subfeature
// token. Core capabilities (the empty token) and the core pure families are
// always provided. A claim for a family covers its subfeatures, so claiming
// http provides http.serve.
func claimProvides(token string) bool {
	if token == "" || coreFamilies[token] {
		return true
	}
	if providedFamilies == nil {
		return true
	}
	if providedFamilies[token] {
		return true
	}
	if i := strings.IndexByte(token, '.'); i > 0 {
		return providedFamilies[token[:i]]
	}
	return false
}

// capabilityRequirement is the family or subfeature token a capability
// belongs to.
func capabilityRequirement(name string) string {
	switch name {
	case "http.serve", "http.stop", "http.address":
		return "http.serve"
	}
	return capabilityFamily(name)
}

// capabilityProvided reports whether a capability belongs to a family or
// subfeature this build provides.
func capabilityProvided(name string) bool {
	if name == "proc.start" && !procSupported {
		return false
	}
	return claimProvides(capabilityRequirement(name))
}

// capabilityRequirementLabel words the requirement for the "not available"
// startup error: "yaml family" or "http.serve subfeature".
func capabilityRequirementLabel(name string) string {
	tok := capabilityRequirement(name)
	if tok == "http.serve" {
		return tok + " subfeature"
	}
	return tok + " family"
}

// stdModuleFamily maps the optional standard-library modules to the family
// or subfeature that provides them (SPEC §8). Core modules are absent from
// the map and always load.
var stdModuleFamily = map[string]string{
	"fetch":  "http",
	"lines":  "fs",
	"router": "http.serve",
}

// stdModuleProvided reports whether a standard-library module is available
// in this build.
func stdModuleProvided(name string) bool {
	fam, optional := stdModuleFamily[name]
	return !optional || claimProvides(fam)
}
