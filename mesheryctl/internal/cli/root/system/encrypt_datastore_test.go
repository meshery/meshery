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
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	serverutils "github.com/meshery/meshery/server/helpers/utils"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

const migrationTestKey = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="

func openMigrationTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "mesherydb.sql")
	db, err := gorm.Open(sqlite.Open(dbPath), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open test database: %v", err)
	}
	if err := db.AutoMigrate(&rawCredential{}, &rawK8sContext{}); err != nil {
		t.Fatalf("migrate test database: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("get test database connection: %v", err)
	}
	t.Cleanup(func() {
		if err := sqlDB.Close(); err != nil {
			t.Errorf("close test database connection: %v", err)
		}
	})
	return db
}

func TestMigrateDatastore_EncryptDryRunAndDecrypt(t *testing.T) {
	t.Setenv(serverutils.EnvDatastoreEncryptionKey, migrationTestKey)
	t.Setenv(serverutils.EnvDatastoreEncryptionKeyFile, "")
	db := openMigrationTestDB(t)

	credentialMap := map[string]interface{}{"token": "credential-token-secret"}
	authMap := map[string]interface{}{"token": "kube-auth-token-secret"}
	clusterMap := map[string]interface{}{"certificate-authority-data": "kube-cluster-cert-secret"}
	credentialJSON, _ := json.Marshal(credentialMap)
	authJSON, _ := json.Marshal(authMap)
	clusterJSON, _ := json.Marshal(clusterMap)
	if err := db.Create(&rawCredential{ID: "credential-1", Secret: string(credentialJSON)}).Error; err != nil {
		t.Fatalf("insert credential: %v", err)
	}
	if err := db.Create(&rawK8sContext{ID: "context-1", Auth: string(authJSON), Cluster: string(clusterJSON)}).Error; err != nil {
		t.Fatalf("insert context: %v", err)
	}

	credentialCount, contextCount, err := migrateDatastore(db, true, false)
	if err != nil {
		t.Fatalf("dry-run migration: %v", err)
	}
	if credentialCount != 1 || contextCount != 1 {
		t.Fatalf("dry-run counts = (%d, %d), want (1, 1)", credentialCount, contextCount)
	}
	var unchangedCredential rawCredential
	if err := db.First(&unchangedCredential, "id = ?", "credential-1").Error; err != nil {
		t.Fatalf("read credential after dry-run: %v", err)
	}
	if unchangedCredential.Secret != string(credentialJSON) {
		t.Fatalf("dry-run changed credential: %s", unchangedCredential.Secret)
	}

	credentialCount, contextCount, err = migrateDatastore(db, false, false)
	if err != nil {
		t.Fatalf("encrypt migration: %v", err)
	}
	if credentialCount != 1 || contextCount != 1 {
		t.Fatalf("encryption counts = (%d, %d), want (1, 1)", credentialCount, contextCount)
	}
	var encryptedCredential rawCredential
	var encryptedContext rawK8sContext
	if err := db.First(&encryptedCredential, "id = ?", "credential-1").Error; err != nil {
		t.Fatalf("read encrypted credential: %v", err)
	}
	if err := db.First(&encryptedContext, "id = ?", "context-1").Error; err != nil {
		t.Fatalf("read encrypted context: %v", err)
	}
	if strings.Contains(encryptedCredential.Secret, "credential-token-secret") ||
		strings.Contains(encryptedContext.Auth, "kube-auth-token-secret") ||
		strings.Contains(encryptedContext.Cluster, "kube-cluster-cert-secret") {
		t.Fatal("datastore migration left plaintext credentials or kubeconfig data")
	}

	var encryptedSecretMap, encryptedAuthMap, encryptedClusterMap map[string]interface{}
	if err := json.Unmarshal([]byte(encryptedCredential.Secret), &encryptedSecretMap); err != nil {
		t.Fatalf("decode encrypted credential: %v", err)
	}
	if err := json.Unmarshal([]byte(encryptedContext.Auth), &encryptedAuthMap); err != nil {
		t.Fatalf("decode encrypted auth: %v", err)
	}
	if err := json.Unmarshal([]byte(encryptedContext.Cluster), &encryptedClusterMap); err != nil {
		t.Fatalf("decode encrypted cluster: %v", err)
	}
	if !serverutils.IsEncryptedMapAtRest(encryptedSecretMap) ||
		!serverutils.IsEncryptedMapAtRest(encryptedAuthMap) ||
		!serverutils.IsEncryptedMapAtRest(encryptedClusterMap) {
		t.Fatal("expected encrypted envelope in each sensitive datastore column")
	}

	credentialCount, contextCount, err = migrateDatastore(db, false, false)
	if err != nil {
		t.Fatalf("repeat encryption migration: %v", err)
	}
	if credentialCount != 0 || contextCount != 0 {
		t.Fatalf("repeat encryption counts = (%d, %d), want (0, 0)", credentialCount, contextCount)
	}

	credentialCount, contextCount, err = migrateDatastore(db, false, true)
	if err != nil {
		t.Fatalf("decrypt migration: %v", err)
	}
	if credentialCount != 1 || contextCount != 1 {
		t.Fatalf("decryption counts = (%d, %d), want (1, 1)", credentialCount, contextCount)
	}
	var decryptedCredential rawCredential
	var decryptedContext rawK8sContext
	if err := db.First(&decryptedCredential, "id = ?", "credential-1").Error; err != nil {
		t.Fatalf("read decrypted credential: %v", err)
	}
	if err := db.First(&decryptedContext, "id = ?", "context-1").Error; err != nil {
		t.Fatalf("read decrypted context: %v", err)
	}
	var gotCredential, gotAuth, gotCluster map[string]interface{}
	if err := json.Unmarshal([]byte(decryptedCredential.Secret), &gotCredential); err != nil {
		t.Fatalf("decode decrypted credential: %v", err)
	}
	if err := json.Unmarshal([]byte(decryptedContext.Auth), &gotAuth); err != nil {
		t.Fatalf("decode decrypted auth: %v", err)
	}
	if err := json.Unmarshal([]byte(decryptedContext.Cluster), &gotCluster); err != nil {
		t.Fatalf("decode decrypted cluster: %v", err)
	}
	if !reflect.DeepEqual(gotCredential, credentialMap) ||
		!reflect.DeepEqual(gotAuth, authMap) ||
		!reflect.DeepEqual(gotCluster, clusterMap) {
		t.Fatalf("decrypted values differ: credential=%#v auth=%#v cluster=%#v", gotCredential, gotAuth, gotCluster)
	}
}

func TestMigrateDatastore_RollsBackOnInvalidRow(t *testing.T) {
	t.Setenv(serverutils.EnvDatastoreEncryptionKey, migrationTestKey)
	t.Setenv(serverutils.EnvDatastoreEncryptionKeyFile, "")
	db := openMigrationTestDB(t)
	if err := db.Create(&rawCredential{ID: "valid", Secret: `{"token":"plain"}`}).Error; err != nil {
		t.Fatalf("insert valid credential: %v", err)
	}
	if err := db.Create(&rawCredential{ID: "invalid", Secret: `not-json`}).Error; err != nil {
		t.Fatalf("insert invalid credential: %v", err)
	}

	if _, _, err := migrateDatastore(db, false, false); err == nil {
		t.Fatal("expected invalid JSON row to fail migration")
	}
	var credential rawCredential
	if err := db.First(&credential, "id = ?", "valid").Error; err != nil {
		t.Fatalf("read credential after failed migration: %v", err)
	}
	if credential.Secret != `{"token":"plain"}` {
		t.Fatalf("failed migration partially changed datastore row: %s", credential.Secret)
	}
}

func TestResolveDatastorePath(t *testing.T) {
	t.Setenv("USER_DATA_FOLDER", filepath.Join(t.TempDir(), "meshery-data"))
	path, err := resolveDatastorePath("")
	if err != nil {
		t.Fatalf("resolve default path: %v", err)
	}
	if want := filepath.Join(os.Getenv("USER_DATA_FOLDER"), "mesherydb.sql"); path != want {
		t.Fatalf("default datastore path = %q, want %q", path, want)
	}
	override := filepath.Join(t.TempDir(), "custom.sql")
	path, err = resolveDatastorePath(override)
	if err != nil || path != override {
		t.Fatalf("explicit datastore path = (%q, %v), want %q", path, err, override)
	}
}

func TestEncryptDatastoreCmd_Flags(t *testing.T) {
	for _, flag := range []string{"db-path", "dry-run", "decrypt"} {
		if encryptDatastoreCmd.Flags().Lookup(flag) == nil {
			t.Errorf("flag --%s missing", flag)
		}
	}
}
