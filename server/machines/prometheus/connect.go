package prometheus

import (
	"context"

	"github.com/meshery/meshery/server/machines"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshery/server/models/connections"
	prometheustelemetry "github.com/meshery/meshery/server/models/telemetry/prometheus"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/meshkit/models/events"
	"github.com/meshery/meshkit/utils"
	"github.com/sirupsen/logrus"
	"github.com/spf13/viper"
)

// ConnectAction checks that the stored Prometheus connection is reachable with
// its stored credential before the connection moves to connected.
type ConnectAction struct{}

func (ca *ConnectAction) ExecuteOnEntry(ctx context.Context, machineCtx interface{}, data interface{}) (machines.EventType, *events.Event, error) {
	return machines.NoOp, nil, nil
}

// Execute runs the health check against the stored connection. Only
// skipCredentialVerification is read from the connect request; when it is
// set, the connection moves to connected without a check.
func (ca *ConnectAction) Execute(ctx context.Context, machineCtx interface{}, data interface{}) (machines.EventType, *events.Event, error) {
	userUUID, systemID := machines.ResolveUserAndSystemID(ctx)

	eventBuilder := events.NewEvent().ActedUpon(userUUID).WithCategory("connection").WithAction("update").FromSystem(systemID).FromOwner(userUUID).WithDescription("Failed to interact with the connection.").WithSeverity(events.Error)

	connPayload, err := utils.Cast[connections.ConnectionPayload](data)
	if err != nil {
		eventBuilder.WithMetadata(map[string]interface{}{"error": err})
		return machines.NoOp, eventBuilder.Build(), err
	}
	if connPayload.SkipCredentialVerification {
		return machines.NoOp, nil, nil
	}

	connection, secret, err := machines.StoredConnection(ctx, connPayload.ID)
	if err != nil {
		return machines.NoOp, eventBuilder.WithMetadata(map[string]interface{}{"error": err}).Build(), err
	}

	if err := CheckHealth(ctx, connection.Metadata, secret); err != nil {
		return machines.NoOp, eventBuilder.WithMetadata(map[string]interface{}{"error": err}).Build(), err
	}
	return machines.NoOp, nil, nil
}

func (ca *ConnectAction) ExecuteOnExit(ctx context.Context, machineCtx interface{}, data interface{}) (machines.EventType, *events.Event, error) {
	return machines.NoOp, nil, nil
}

// CheckHealth calls the health endpoint of the Prometheus at the metadata's url,
// authenticated with the credential secret.
func CheckHealth(ctx context.Context, metadata map[string]interface{}, secret map[string]interface{}) error {
	logLevel := viper.GetInt("LOG_LEVEL")
	if viper.GetBool("DEBUG") {
		logLevel = int(logrus.DebugLevel)
	}
	log, err := logger.New("meshery", logger.Options{
		Format:   logger.SyslogLogFormat,
		LogLevel: logLevel,
	})
	if err != nil {
		return models.ErrInitLogger(err)
	}

	promConn, err := utils.MarshalAndUnmarshal[map[string]interface{}, connections.PromConn](metadata)
	if err != nil {
		return err
	}

	promClient := prometheustelemetry.New(promConn.URL, models.CredentialAuthSecret(secret), log)
	if _, err := promClient.Health(ctx); err != nil {
		return models.ErrPrometheusScan(err)
	}
	return nil
}
