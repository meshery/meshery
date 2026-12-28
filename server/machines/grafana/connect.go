package grafana

import (
	"context"

	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshery/server/models/connections"
	grafanatelemetry "github.com/meshery/meshery/server/models/telemetry/grafana"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/meshkit/utils"
	"github.com/sirupsen/logrus"
	"github.com/spf13/viper"
)

// CheckHealth calls the health endpoint of the Grafana at the metadata's url,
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

	grafanaConn, err := utils.MarshalAndUnmarshal[map[string]interface{}, connections.GrafanaConn](metadata)
	if err != nil {
		return err
	}

	grafanaClient := grafanatelemetry.New(grafanaConn.URL, models.CredentialAuthSecret(secret), log)
	if _, err := grafanaClient.Health(ctx); err != nil {
		return models.ErrGrafanaScan(err)
	}
	return nil
}
