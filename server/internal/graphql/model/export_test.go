package model

import (
	"time"

	"github.com/meshery/meshkit/utils"
)

// CurrentTCPCheckForTest returns the active tcpCheck function for test-only wrapping.
func CurrentTCPCheckForTest() func(hp *utils.HostPort, mock *utils.MockOptions) bool {
	return tcpCheck
}

// SetTCPCheckForTest overrides tcpCheck in unit tests and returns a restore function.
func SetTCPCheckForTest(fn func(hp *utils.HostPort, mock *utils.MockOptions) bool) func() {
	prev := tcpCheck
	tcpCheck = fn
	return func() {
		tcpCheck = prev
	}
}

// SetBrokerPollIntervalForTest overrides brokerPollInterval in unit tests and returns a restore function.
func SetBrokerPollIntervalForTest(d time.Duration) func() {
	prev := brokerPollInterval
	brokerPollInterval = d
	return func() {
		brokerPollInterval = prev
	}
}
