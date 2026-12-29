// Copyright 2026 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

// Package regexp holds regular expressions shared between modules.
package regexp

import "regexp"

// teamSegment matches a group or team name. Like the Team CRD pattern it excludes "--".
const teamSegment = `[a-z0-9]+(?:-[a-z0-9]+)*`

// ResourceID matches an ID in the format <group>--<team>--<name> and captures
// the three parts. Only the name may contain "--".
var ResourceID = regexp.MustCompile(`^(` + teamSegment + `)--(` + teamSegment + `)--([a-z0-9-]+)$`)
