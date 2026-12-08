// Copyright 2025 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package util

import (
	"github.com/telekom/controlplane/identity/pkg/api"
)

func MergeProtocolMappers(existingMappers,
	newMappers *[]api.ProtocolMapperRepresentation,
) *[]api.ProtocolMapperRepresentation {
	if newMappers == nil {
		return existingMappers
	}
	if existingMappers == nil {
		return newMappers
	}
	for _, mapper := range *newMappers {
		found := false
		for i, existingMapper := range *existingMappers {
			if existingMapper.Name != nil && mapper.Name != nil && *existingMapper.Name == *mapper.Name {
				(*existingMappers)[i] = *MergeProtocolMapperRepresentation(&existingMapper, &mapper)
				found = true
				break
			}
		}
		if !found {
			*existingMappers = append(*existingMappers, mapper)
		}
	}

	return existingMappers
}

func MergeProtocolMapperRepresentation(existingMapper,
	newMapper *api.ProtocolMapperRepresentation,
) *api.ProtocolMapperRepresentation {
	// ID stays the same
	existingMapper.Name = newMapper.Name
	existingMapper.Protocol = newMapper.Protocol
	existingMapper.ProtocolMapper = newMapper.ProtocolMapper
	existingMapper.Config = newMapper.Config

	return existingMapper
}
