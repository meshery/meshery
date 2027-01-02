// Copyright Meshery Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package system

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	serverutils "github.com/meshery/meshery/server/helpers/utils"
	"github.com/spf13/cobra"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

var (
	datastorePathFlag string
	datastoreDryRun   bool
	datastoreDecrypt  bool
)

var encryptDatastoreCmd = &cobra.Command{
	Use:   "encrypt-datastore",
	Short: "Encrypt or decrypt sensitive values in the local datastore",
	Long: `Encrypt or decrypt credential secrets and Kubernetes context auth and cluster
data in the local SQLite datastore. Stop the Meshery server before running this
command and retain a secure backup of the datastore and encryption key.`,
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) (retErr error) {
		if err := validateDatastoreEncryptionKey(); err != nil {
			return err
		}
		dbPath, err := resolveDatastorePath(datastorePathFlag)
		if err != nil {
			return err
		}
		if _, err := os.Stat(dbPath); err != nil {
			return fmt.Errorf("access datastore %q: %w", dbPath, err)
		}
		if !datastoreDryRun && !utils.SilentFlag {
			confirmed, err := utils.AskForConfirmation("This will modify the local datastore. Ensure Meshery is stopped and a backup is available. Continue?")
			if err != nil {
				return err
			}
			if !confirmed {
				utils.Log.Info("Datastore migration aborted.")
				return nil
			}
		}

		db, err := gorm.Open(sqlite.Open(dbPath), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
		if err != nil {
			return fmt.Errorf("open datastore %q: %w", dbPath, err)
		}
		sqlDB, err := db.DB()
		if err != nil {
			return fmt.Errorf("get datastore connection: %w", err)
		}
		defer func() {
			if err := sqlDB.Close(); err != nil && retErr == nil {
				retErr = fmt.Errorf("close datastore connection: %w", err)
			}
		}()

		credentials, contexts, err := migrateDatastore(db, datastoreDryRun, datastoreDecrypt)
		if err != nil {
			return err
		}
		action := "encrypted"
		if datastoreDecrypt {
			action = "decrypted"
		}
		if datastoreDryRun {
			action = "would be " + action
		}
		utils.Log.Infof("Datastore migration complete: %d credential(s) and %d Kubernetes context(s) %s.", credentials, contexts, action)
		return nil
	},
}

func init() {
	encryptDatastoreCmd.Flags().StringVar(&datastorePathFlag, "db-path", "", "path to the local SQLite datastore")
	encryptDatastoreCmd.Flags().BoolVar(&datastoreDryRun, "dry-run", false, "report changes without modifying the datastore")
	encryptDatastoreCmd.Flags().BoolVar(&datastoreDecrypt, "decrypt", false, "decrypt values instead of encrypting them")
}

type rawCredential struct {
	ID     string `gorm:"primaryKey"`
	Secret string
}

func (rawCredential) TableName() string { return "credentials" }

type rawK8sContext struct {
	ID      string `gorm:"primaryKey"`
	Auth    string
	Cluster string
}

func (rawK8sContext) TableName() string { return "k8s_contexts" }

func resolveDatastorePath(override string) (string, error) {
	if override != "" {
		return override, nil
	}
	dataDir := os.Getenv("USER_DATA_FOLDER")
	if dataDir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("resolve Meshery data directory: %w", err)
		}
		if home == "" {
			return "", fmt.Errorf("resolve Meshery data directory: home directory is empty")
		}
		dataDir = filepath.Join(home, ".meshery", "config")
	}
	return filepath.Join(dataDir, "mesherydb.sql"), nil
}

func migrateDatastore(db *gorm.DB, dryRun, decrypt bool) (int, int, error) {
	if err := validateDatastoreEncryptionKey(); err != nil {
		return 0, 0, err
	}

	hasCredentials := db.Migrator().HasTable(&rawCredential{})
	hasContexts := db.Migrator().HasTable(&rawK8sContext{})
	if !hasCredentials && !hasContexts {
		return 0, 0, fmt.Errorf("datastore has neither a credentials nor a k8s_contexts table")
	}

	credentialCount, contextCount := 0, 0
	err := db.Transaction(func(tx *gorm.DB) error {
		var err error
		if hasCredentials {
			credentialCount, err = migrateCredentialRows(tx, dryRun, decrypt)
			if err != nil {
				return err
			}
		}
		if hasContexts {
			contextCount, err = migrateK8sContextRows(tx, dryRun, decrypt)
			if err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return 0, 0, fmt.Errorf("datastore migration failed: %w", err)
	}
	return credentialCount, contextCount, nil
}

func validateDatastoreEncryptionKey() error {
	if !serverutils.AtRestEncryptionEnabled() {
		return fmt.Errorf("configure %s or %s before migrating the datastore", serverutils.EnvDatastoreEncryptionKey, serverutils.EnvDatastoreEncryptionKeyFile)
	}
	if err := serverutils.ValidateAtRestEncryptionConfig(); err != nil {
		return fmt.Errorf("invalid datastore encryption configuration: %w", err)
	}
	return nil
}

func migrateCredentialRows(tx *gorm.DB, dryRun, decrypt bool) (int, error) {
	var rows []rawCredential
	if err := tx.Find(&rows).Error; err != nil {
		return 0, fmt.Errorf("read credentials: %w", err)
	}
	changed := 0
	for _, row := range rows {
		value, needsUpdate, err := transformJSONMap(row.Secret, decrypt)
		if err != nil {
			return 0, fmt.Errorf("transform credential %q secret: %w", row.ID, err)
		}
		if !needsUpdate {
			continue
		}
		changed++
		if !dryRun {
			if err := tx.Model(&rawCredential{}).Where("id = ?", row.ID).Update("secret", value).Error; err != nil {
				return 0, fmt.Errorf("update credential %q secret: %w", row.ID, err)
			}
		}
	}
	return changed, nil
}

func migrateK8sContextRows(tx *gorm.DB, dryRun, decrypt bool) (int, error) {
	var rows []rawK8sContext
	if err := tx.Find(&rows).Error; err != nil {
		return 0, fmt.Errorf("read Kubernetes contexts: %w", err)
	}
	changed := 0
	for _, row := range rows {
		auth, authChanged, err := transformJSONMap(row.Auth, decrypt)
		if err != nil {
			return 0, fmt.Errorf("transform Kubernetes context %q auth: %w", row.ID, err)
		}
		cluster, clusterChanged, err := transformJSONMap(row.Cluster, decrypt)
		if err != nil {
			return 0, fmt.Errorf("transform Kubernetes context %q cluster: %w", row.ID, err)
		}
		if !authChanged && !clusterChanged {
			continue
		}
		changed++
		if !dryRun {
			updates := make(map[string]interface{}, 2)
			if authChanged {
				updates["auth"] = auth
			}
			if clusterChanged {
				updates["cluster"] = cluster
			}
			if err := tx.Model(&rawK8sContext{}).Where("id = ?", row.ID).Updates(updates).Error; err != nil {
				return 0, fmt.Errorf("update Kubernetes context %q: %w", row.ID, err)
			}
		}
	}
	return changed, nil
}

func transformJSONMap(value string, decrypt bool) (string, bool, error) {
	if strings.TrimSpace(value) == "" || strings.TrimSpace(value) == "null" {
		return value, false, nil
	}
	decoder := json.NewDecoder(strings.NewReader(value))
	decoder.UseNumber()
	var data map[string]interface{}
	if err := decoder.Decode(&data); err != nil {
		return "", false, fmt.Errorf("decode JSON map: %w", err)
	}
	if err := decoder.Decode(new(interface{})); err != io.EOF {
		if err == nil {
			return "", false, fmt.Errorf("decode JSON map: unexpected trailing value")
		}
		return "", false, fmt.Errorf("decode JSON map: %w", err)
	}
	if len(data) == 0 {
		return value, false, nil
	}

	var transformed map[string]interface{}
	var err error
	if decrypt {
		if !serverutils.IsEncryptedMapAtRest(data) {
			return value, false, nil
		}
		transformed, err = serverutils.DecryptMapAtRest(data)
	} else {
		transformed, err = serverutils.EncryptMapAtRest(data)
	}
	if err != nil {
		return "", false, err
	}
	encoded, err := json.Marshal(transformed)
	if err != nil {
		return "", false, fmt.Errorf("encode JSON map: %w", err)
	}
	if string(encoded) == value {
		return value, false, nil
	}
	return string(encoded), true, nil
}
