// Copyright 2026 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package listenerdelivery

import (
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

func TestListenerDelivery(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "ListenerDelivery Suite")
}
