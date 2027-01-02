package core

import (
	"context"
	"time"

	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/meshkit/models/meshmodel/registry"
	pattern "github.com/meshery/schemas/models/v1beta3/design"
)

type ProcessPatternOptions struct {
	Context                context.Context
	Provider               models.Provider
	Pattern                pattern.PatternFile
	PrefObj                *models.Preference
	UserID                 string
	IsDelete               bool
	Validate               bool
	DryRun                 bool
	SkipCRDAndOperator     bool
	UpgradeExistingRelease bool
	// WaitForReady is opt-in and off by default: deploy/undeploy poll each
	// component until ready/gone instead of succeeding on API acceptance.
	WaitForReady bool
	WaitTimeout  time.Duration
	// PerContextDependencies is opt-in and off by default: when enabled on
	// Kubernetes-only designs, dependency readiness is evaluated independently
	// for each selected context so a failure on one cluster does not withhold
	// dependents on healthy clusters.
	PerContextDependencies bool
	SkipPrintLogs          bool
	Registry               *registry.RegistryManager
	EventBroadcaster       *models.Broadcast
	Log                    logger.Handler
}
