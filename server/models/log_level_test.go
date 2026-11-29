package models

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sirupsen/logrus"
	"github.com/spf13/viper"
)

// setLogLevelEnv sets the environment variable key for the test, or unsets it
// when set is false, whatever the outer environment holds. t.Setenv restores
// it afterwards.
func setLogLevelEnv(t *testing.T, key, value string, set bool) {
	t.Helper()
	t.Setenv(key, value)
	if !set {
		if err := os.Unsetenv(key); err != nil {
			t.Fatalf("os.Unsetenv(%s) failed with error: %v", key, err)
		}
	}
}

// newLogLevelTestViper returns a viper that reads the environment, as main's
// does.
func newLogLevelTestViper() *viper.Viper {
	v := viper.New()
	v.AutomaticEnv()
	return v
}

func TestResolveLogLevelFromEnvironment(t *testing.T) {
	tests := []struct {
		name      string
		logLevel  string
		set       bool
		debug     string
		want      logrus.Level
		wantError bool
		// wantInUse is the level the warning must say the server uses, and
		// notInUse a level it must not claim.
		wantInUse string
		notInUse  string
	}{
		{name: "unset", want: logrus.InfoLevel},
		{name: "empty", logLevel: "", set: true, want: logrus.InfoLevel},
		{name: "only whitespace", logLevel: "  ", set: true, want: logrus.InfoLevel},
		{name: "panic", logLevel: "0", set: true, want: logrus.PanicLevel},
		{name: "warn", logLevel: "3", set: true, want: logrus.WarnLevel},
		{name: "debug number", logLevel: "5", set: true, want: logrus.DebugLevel},
		{name: "trace", logLevel: "6", set: true, want: logrus.TraceLevel},
		{name: "surrounding whitespace", logLevel: " 2 ", set: true, want: logrus.ErrorLevel},
		{name: "level name", logLevel: "debug", set: true, want: logrus.InfoLevel, wantError: true, wantInUse: "4 (info)"},
		{name: "above trace", logLevel: "7", set: true, want: logrus.InfoLevel, wantError: true},
		{name: "negative", logLevel: "-1", set: true, want: logrus.InfoLevel, wantError: true},
		{name: "fraction", logLevel: "4.5", set: true, want: logrus.InfoLevel, wantError: true},
		{name: "DEBUG overrides a valid level", logLevel: "2", set: true, debug: "true", want: logrus.DebugLevel},
		{name: "DEBUG overrides trace", logLevel: "6", set: true, debug: "true", want: logrus.DebugLevel},
		{name: "DEBUG with an invalid level still reports it", logLevel: "verbose", set: true, debug: "true", want: logrus.DebugLevel, wantError: true, wantInUse: "5 (debug)", notInUse: "info"},
		{name: "DEBUG false keeps the level", logLevel: "3", set: true, debug: "false", want: logrus.WarnLevel},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			setLogLevelEnv(t, "LOG_LEVEL", tc.logLevel, tc.set)
			setLogLevelEnv(t, "DEBUG", tc.debug, tc.debug != "")

			got, err := ResolveLogLevel(newLogLevelTestViper())

			if got != tc.want {
				t.Errorf("ResolveLogLevel() level = %v, want %v", got, tc.want)
			}
			if tc.wantError {
				if err == nil {
					t.Fatalf("ResolveLogLevel() error = nil, want an error naming LOG_LEVEL %q", tc.logLevel)
				}
				// The warning is all an operator sees, so it must name the bad value.
				if !strings.Contains(err.Error(), tc.logLevel) {
					t.Errorf("ResolveLogLevel() error = %q, want it to contain the value %q", err, tc.logLevel)
				}
				if tc.wantInUse != "" && !strings.Contains(err.Error(), tc.wantInUse) {
					t.Errorf("ResolveLogLevel() error = %q, want it to name the level in use, %q", err, tc.wantInUse)
				}
				if tc.notInUse != "" && strings.Contains(err.Error(), tc.notInUse) {
					t.Errorf("ResolveLogLevel() error = %q, want it not to claim %q", err, tc.notInUse)
				}
			} else if err != nil {
				t.Errorf("ResolveLogLevel() error = %v, want nil", err)
			}
		})
	}
}

// TestResolveLogLevelFromConfigFile reads LOG_LEVEL from a server-config.env,
// as main does when the environment does not set it.
func TestResolveLogLevelFromConfigFile(t *testing.T) {
	tests := []struct {
		name      string
		contents  string
		want      logrus.Level
		wantError bool
	}{
		{name: "shipped default", contents: "LOG_LEVEL=4\n", want: logrus.InfoLevel},
		{name: "trace", contents: "LOG_LEVEL=6\n", want: logrus.TraceLevel},
		{name: "level name", contents: "LOG_LEVEL=info\n", want: logrus.InfoLevel, wantError: true},
		{name: "no LOG_LEVEL line", contents: "# nothing here\n", want: logrus.InfoLevel},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			setLogLevelEnv(t, "LOG_LEVEL", "", false)
			setLogLevelEnv(t, "DEBUG", "", false)
			path := filepath.Join(t.TempDir(), "server-config.env")
			if err := os.WriteFile(path, []byte(tc.contents), 0o600); err != nil {
				t.Fatalf("os.WriteFile(%s) failed with error: %v", path, err)
			}
			v := newLogLevelTestViper()
			v.SetConfigFile(path)
			if err := v.ReadInConfig(); err != nil {
				t.Fatalf("ReadInConfig() failed with error: %v", err)
			}

			got, err := ResolveLogLevel(v)

			if got != tc.want {
				t.Errorf("ResolveLogLevel() level = %v, want %v", got, tc.want)
			}
			if gotError := err != nil; gotError != tc.wantError {
				t.Errorf("ResolveLogLevel() error = %v, want error: %v", err, tc.wantError)
			}
		})
	}
}

// TestResolveLogLevelWithoutConfigFile covers a server started from a folder
// with no server-config.env and no LOG_LEVEL in the environment. It used to log
// nothing at all, because the level came out as 0 (panic only).
func TestResolveLogLevelWithoutConfigFile(t *testing.T) {
	setLogLevelEnv(t, "LOG_LEVEL", "", false)
	setLogLevelEnv(t, "DEBUG", "", false)
	v := newLogLevelTestViper()
	v.SetConfigFile(filepath.Join(t.TempDir(), "server-config.env"))
	if err := v.ReadInConfig(); err == nil {
		t.Fatal("ReadInConfig() of a missing file returned nil, want an error")
	}

	got, err := ResolveLogLevel(v)

	if got != logrus.InfoLevel || err != nil {
		t.Errorf("ResolveLogLevel() = %v, %v, want %v, nil", got, err, logrus.InfoLevel)
	}
}
