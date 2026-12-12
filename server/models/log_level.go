package models

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/sirupsen/logrus"
	"github.com/spf13/viper"
)

// defaultLogLevel is the level the server logs at when LOG_LEVEL is unset or
// invalid, as the environment variable docs describe.
const defaultLogLevel = logrus.InfoLevel

// ResolveLogLevel decides the level Meshery Server logs at from LOG_LEVEL and
// DEBUG in v, which may come from the environment or server-config.env.
//
// LOG_LEVEL is a whole number from 0 (panic) to 6 (trace); surrounding
// whitespace is trimmed. An unset or empty LOG_LEVEL gives the default, 4
// (info). Any other value also gives the default, and the returned error
// names it and the level in use, so the caller can warn once its logger
// exists. The level must not drop to 0 by accident: viper's GetInt returns 0
// for a value it cannot parse, and 0 logs panics only, which hides every other
// line, errors included.
//
// DEBUG=true forces 5 (debug), whatever LOG_LEVEL holds; an invalid LOG_LEVEL
// is still reported.
func ResolveLogLevel(v *viper.Viper) (logrus.Level, error) {
	level := defaultLogLevel
	invalid := ""
	if configured := strings.TrimSpace(v.GetString("LOG_LEVEL")); configured != "" {
		n, convErr := strconv.Atoi(configured)
		if convErr == nil && n >= int(logrus.PanicLevel) && n <= int(logrus.TraceLevel) {
			level = logrus.Level(n)
		} else {
			invalid = configured
		}
	}
	if v.GetBool("DEBUG") {
		level = logrus.DebugLevel
	}
	if invalid != "" {
		return level, fmt.Errorf("LOG_LEVEL %q is not a whole number from 0 to 6; using %d (%s) instead", invalid, level, level)
	}
	return level, nil
}
