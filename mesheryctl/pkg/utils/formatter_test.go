package utils

import (
	"bytes"
	"strings"
	"testing"

	log "github.com/sirupsen/logrus"
	"github.com/spf13/viper"
)

func TestSetupMeshkitLogger(t *testing.T) {
	tests := []struct {
		name          string
		viperLogLevel int
		debugLevel    bool
		wantDebug     bool
		wantInfo      bool
	}{
		{
			name:          "debugLevel true overrides viper InfoLevel",
			viperLogLevel: int(log.InfoLevel),
			debugLevel:    true,
			wantDebug:     true,
			wantInfo:      true,
		},
		{
			name:          "debugLevel false preserves viper InfoLevel",
			viperLogLevel: int(log.InfoLevel),
			debugLevel:    false,
			wantDebug:     false,
			wantInfo:      true,
		},
		{
			name:          "debugLevel false preserves viper DebugLevel",
			viperLogLevel: int(log.DebugLevel),
			debugLevel:    false,
			wantDebug:     true,
			wantInfo:      true,
		},
		{
			name:          "debugLevel false preserves viper ErrorLevel",
			viperLogLevel: int(log.ErrorLevel),
			debugLevel:    false,
			wantDebug:     false,
			wantInfo:      false,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Cleanup(viper.Reset)
			viper.Set("LOG_LEVEL", tc.viperLogLevel)
			var buf bytes.Buffer
			l := SetupMeshkitLogger("test-logger", tc.debugLevel, &buf)
			l.Debug("debug-msg")
			l.Info("info-msg")
			gotDebug := strings.Contains(buf.String(), "debug-msg")
			gotInfo := strings.Contains(buf.String(), "info-msg")
			if gotDebug != tc.wantDebug {
				t.Errorf("debug log emitted = %v, want %v (output: %q)", gotDebug, tc.wantDebug, buf.String())
			}
			if gotInfo != tc.wantInfo {
				t.Errorf("info log emitted = %v, want %v (output: %q)", gotInfo, tc.wantInfo, buf.String())
			}
		})
	}
}
