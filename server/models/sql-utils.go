package models

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"unicode"

	"github.com/meshery/meshkit/database"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/meshkit/utils"
	"github.com/spf13/viper"
	"gorm.io/gorm"
)

// SanitizeOrderInput takes in the "order by" query, a validColums
// string slice and returns a sanitized query
//
// it will allow to run order by query only on the columns that are present
// in the validColumns string slice, if any other column is requested in the
// query then it will be IGNORED and an empty query would be returned instead
//
// SanitizeOrderInput also expects the query to be no longer than two words, that is
// the query may look like "updatedAt DESC" or "name ASC"
//
// The `order` query parameter is camelCase on the wire ("?order=updatedAt desc")
// while validColumns are the snake_case database columns the ORDER BY runs
// against, so the requested column is folded to snake_case before matching.
// Callers therefore pass DB columns only, and never need to list a key twice to
// accept both spellings. Legacy snake_case callers keep working because a
// snake_case identifier folds to itself.
//
// The returned column is always one of validColumns and is never echoed back
// from user input, which is what keeps the result safe to interpolate into an
// ORDER BY clause.
func SanitizeOrderInput(order string, validColumns []string) string {
	parsedOrderStr := strings.Split(order, " ")
	if len(parsedOrderStr) != 2 {
		return ""
	}

	inputCol := toSnakeCase(parsedOrderStr[0])
	typ := strings.ToLower(parsedOrderStr[1])
	for _, col := range validColumns {
		if col == inputCol {
			if typ == "desc" {
				return fmt.Sprintf("%s desc", col)
			}

			return fmt.Sprintf("%s asc", col)
		}
	}

	return ""
}

// likeEscaper escapes the characters that LIKE treats specially (%, _ and the
// backslash escape character itself) so that a user's search text matches
// literally. strings.NewReplacer substitutes them all in a single pass, so the
// order of the pairs does not matter.
var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

// LiteralContainsPattern returns a LIKE pattern that matches any value
// containing search as a literal substring, keeping the case of search.
// Without escaping, a search for "my_design" would also match "my-design", and
// a search for "%" would match every row.
//
// The pattern relies on a backslash escape character, so it must be used with
// an explicit escape clause: `name LIKE ? ESCAPE '\'`.
func LiteralContainsPattern(search string) string {
	return "%" + likeEscaper.Replace(search) + "%"
}

// containsLikePattern is LiteralContainsPattern for a lowercased search, for
// use against a lowercased column: `lower(name) LIKE ? ESCAPE '\'`.
func containsLikePattern(search string) string {
	return LiteralContainsPattern(strings.ToLower(search))
}

// toSnakeCase folds a camelCase wire identifier onto the snake_case database
// column it maps to ("createdAt" -> "created_at", "subType" -> "sub_type").
// An identifier that is already snake_case has no uppercase runes and so folds
// to itself.
func toSnakeCase(s string) string {
	var b strings.Builder
	runes := []rune(s)

	for i, r := range runes {
		if !unicode.IsUpper(r) {
			b.WriteRune(r)
			continue
		}
		// Break only at a lower-to-upper boundary so an acronym run stays
		// intact: "userID" folds to "user_id" rather than "user_i_d".
		if i > 0 && !unicode.IsUpper(runes[i-1]) {
			b.WriteByte('_')
		}
		b.WriteRune(unicode.ToLower(r))
	}

	return b.String()
}

var (
	dbHandler database.Handler
	mx        sync.Mutex
)

// UserDataFolder returns the directory containing mesherydb.sql, matching
// USER_DATA_FOLDER when configured and otherwise falling back to ~/.meshery/config
// via os.UserHomeDir (or utils.GetHome if os.UserHomeDir fails).
func UserDataFolder() string {
	if dir := viper.GetString("USER_DATA_FOLDER"); dir != "" {
		return dir
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, ".meshery", "config")
	}
	return filepath.Join(utils.GetHome(), ".meshery", "config")
}

// setNewDBInstance opens the database and, only if that works, makes it the package's
// handler. A failure leaves any handler that is already in place untouched.
func setNewDBInstance() error {
	mx.Lock()
	defer mx.Unlock()

	// Initialize Logger instance
	logLevel := viper.GetInt("LOG_LEVEL")
	log, err := logger.New("meshery", logger.Options{
		Format:   logger.SyslogLogFormat,
		LogLevel: logLevel,
	})
	if err != nil {
		return ErrInitLogger(err)
	}

	handler, err := database.New(database.Options{
		Filename: fmt.Sprintf("file:%s/mesherydb.sql?cache=private&mode=rwc&_busy_timeout=10000&_journal_mode=WAL", viper.GetString("USER_DATA_FOLDER")),
		Engine:   database.SQLITE,
		Logger:   log,
	})
	if err != nil {
		return ErrInitializeDBHandler(err)
	}

	dbHandler = handler
	return nil
}

// GetNewDBInstance opens the database and returns its handler. It returns an error,
// and no handler, when the database cannot be opened, because database.New hands back
// an empty handler with a nil *gorm.DB in that case.
func GetNewDBInstance() (*database.Handler, error) {
	if err := setNewDBInstance(); err != nil {
		return nil, err
	}
	return &dbHandler, nil
}

func GetDBInstance() *database.Handler {
	return &dbHandler
}

// withSerializedWriteTransaction runs fn in a transaction that holds SQLite's
// write lock before its first read. A deferred SQLite WAL transaction cannot
// upgrade its read snapshot after another writer commits, so concurrent
// read-then-write callers must serialize on the write lock instead.
func withSerializedWriteTransaction(db *database.Handler, fn func(tx *gorm.DB) error) error {
	var callbackErr error
	run := func(tx *gorm.DB) error {
		callbackErr = fn(tx)
		return callbackErr
	}
	if db.Name() != database.SQLITE {
		err := db.Transaction(func(tx *gorm.DB) error {
			return run(tx.Session(&gorm.Session{SkipDefaultTransaction: true}))
		})
		if err != nil && callbackErr == nil {
			return ErrDBCreate(err)
		}
		return err
	}

	enteredConn := false
	err := db.Connection(func(conn *gorm.DB) error {
		enteredConn = true
		tx := conn.Session(&gorm.Session{SkipDefaultTransaction: true})
		if err := tx.Exec("BEGIN IMMEDIATE").Error; err != nil {
			return ErrDBLock(err)
		}
		committed := false
		defer func() {
			if !committed {
				_ = tx.Exec("ROLLBACK").Error
			}
		}()
		if err := run(tx); err != nil {
			return err
		}
		if err := tx.Exec("COMMIT").Error; err != nil {
			return ErrDBCreate(err)
		}
		committed = true
		return nil
	})
	if err != nil && !enteredConn {
		return ErrDBLock(err)
	}
	return err
}
