// Copyright 2025 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package security

import (
	"strings"

	"github.com/telekom/controlplane/common-server/pkg/problems"
	"github.com/telekom/controlplane/common-server/pkg/server/middleware/util"
)

type ValueDecoder func(map[string]any, string) (string, problems.Problem)

// ValuesDecoders is a map of custom decoders for values in the claims map
var defaultValuesDecoders = map[string]ValueDecoder{
	"group": func(m map[string]any, _ string) (string, problems.Problem) {
		return clientIdPart(m, 0)
	},
	"team": func(m map[string]any, _ string) (string, problems.Problem) {
		return clientIdPart(m, 1)
	},
}

// clientIdPart returns the group (0) or team (1) of a "<group>--<team>--<name>" clientId.
// Only the name may contain "--".
func clientIdPart(claims map[string]any, index int) (string, problems.Problem) {
	client, ok := util.NotNilOfType[string](claims["clientId"])
	if !ok {
		return "", invalidCtx
	}
	parts := strings.SplitN(client, "--", 3)
	if len(parts) != 3 || parts[index] == "" {
		return "", invalidCtx
	}
	return parts[index], nil
}

// DecodeValue decodes a value from the claims map using a custom decoder if available
// If not, it will try to get the value directly from the claims map
func DecodeValue(decoders map[string]ValueDecoder, claims map[string]any, key string) (string, problems.Problem) {
	decoder, ok := decoders[key]
	if !ok {
		val, ok := util.GetValue[string](claims, key)
		if !ok || val == "" {
			return "", invalidCtxField(key)
		}
		return val, nil
	}
	return decoder(claims, key)
}
