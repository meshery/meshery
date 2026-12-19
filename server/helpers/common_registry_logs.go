package helpers

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/meshery/schemas/models/core"

	gofrs "github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/models"
	mutils "github.com/meshery/meshkit/utils"
	"github.com/meshery/schemas/models/v1alpha3/relationship"
	"github.com/meshery/schemas/models/v1beta1/connection"
	"github.com/meshery/schemas/models/v1beta3/component"

	"github.com/spf13/viper"

	"github.com/meshery/meshkit/models/events"
	_models "github.com/meshery/meshkit/models/meshmodel/core/v1beta1"
	entity "github.com/meshery/meshkit/models/meshmodel/entity"
	meshmodel "github.com/meshery/meshkit/models/meshmodel/registry"
)

type EntityErrorCount struct {
	Attempt int
	Error   error
}

type EntityTypeCountWithErrors struct {
	Model        map[string]EntityErrorCount
	Component    map[string]EntityErrorCount
	Relationship map[core.Uuid]EntityErrorCount
	Policy       map[core.Uuid]EntityErrorCount
	Registry     map[string]EntityErrorCount
	mu           sync.Mutex
}

type logRegistryHandler struct {
	NonImportModel   map[string]_models.EntitySummary
	RegisterAttempts map[string]*EntityTypeCountWithErrors
}

var (
	LogHandler    logRegistryHandler
	registryLogMu sync.Mutex
)

func init() {
	LogHandler = logRegistryHandler{
		NonImportModel:   make(map[string]_models.EntitySummary),
		RegisterAttempts: make(map[string]*EntityTypeCountWithErrors),
	}
}

// attemptsFor returns the per-registrant counters, creating them under registryLogMu.
// Callers lock attempts.mu before touching the inner maps, and never hold attempts.mu
// while taking registryLogMu.
func attemptsFor(host string) *EntityTypeCountWithErrors {
	registryLogMu.Lock()
	defer registryLogMu.Unlock()

	if LogHandler.RegisterAttempts == nil {
		LogHandler.RegisterAttempts = make(map[string]*EntityTypeCountWithErrors)
	}

	attempts := LogHandler.RegisterAttempts[host]
	if attempts == nil {
		attempts = &EntityTypeCountWithErrors{
			Model:        make(map[string]EntityErrorCount),
			Component:    make(map[string]EntityErrorCount),
			Relationship: make(map[core.Uuid]EntityErrorCount),
			Policy:       make(map[core.Uuid]EntityErrorCount),
			Registry:     make(map[string]EntityErrorCount),
		}
		LogHandler.RegisterAttempts[host] = attempts
		return attempts
	}

	if attempts.Model == nil {
		attempts.Model = make(map[string]EntityErrorCount)
	}
	if attempts.Component == nil {
		attempts.Component = make(map[string]EntityErrorCount)
	}
	if attempts.Relationship == nil {
		attempts.Relationship = make(map[core.Uuid]EntityErrorCount)
	}
	if attempts.Policy == nil {
		attempts.Policy = make(map[core.Uuid]EntityErrorCount)
	}
	if attempts.Registry == nil {
		attempts.Registry = make(map[string]EntityErrorCount)
	}
	return attempts
}

func withAttempts(host string, fn func(*EntityTypeCountWithErrors)) {
	attempts := attemptsFor(host)
	attempts.mu.Lock()
	defer attempts.mu.Unlock()
	fn(attempts)
}

func recordStringAttempt(m map[string]EntityErrorCount, key string, err error) int {
	if entityCount, ok := m[key]; ok {
		entityCount.Attempt++
		m[key] = entityCount
		return entityCount.Attempt
	}
	m[key] = EntityErrorCount{Attempt: 1, Error: err}
	return 1
}

func recordUUIDAttempt(m map[core.Uuid]EntityErrorCount, key core.Uuid, err error) int {
	if entityCount, ok := m[key]; ok {
		entityCount.Attempt++
		m[key] = entityCount
		return entityCount.Attempt
	}
	m[key] = EntityErrorCount{Attempt: 1, Error: err}
	return 1
}

func incrementSummary(host string, update func(*_models.EntitySummary)) {
	registryLogMu.Lock()
	defer registryLogMu.Unlock()

	if LogHandler.NonImportModel == nil {
		LogHandler.NonImportModel = make(map[string]_models.EntitySummary)
	}
	current := LogHandler.NonImportModel[host]
	update(&current)
	LogHandler.NonImportModel[host] = current
}

func HandleError(c connection.Connection, en entity.Entity, err error, isModelError bool, isRegistrantError bool) {
	host := meshmodel.HostnameToPascalCase(c.Kind)

	switch entity := en.(type) {
	case *component.ComponentDefinition:
		entityName := "[ " + entity.Model.Name + " " + entity.Model.Model.Version + " ]" + "( " + entity.DisplayName + " )"
		isAnnotation := entity.Metadata.IsAnnotation
		if entity.Component.Schema == "" && !isAnnotation && err == nil {
			err = meshmodel.ErrEmptySchema()
		}
		if err != nil {
			handleModelOrRegistrantError(c, entity.Model.Name, err, isModelError, isRegistrantError)

			var attempt int
			withAttempts(host, func(attempts *EntityTypeCountWithErrors) {
				attempt = recordStringAttempt(attempts.Component, entityName, err)
			})
			if attempt == 1 {
				incrementSummary(host, func(summary *_models.EntitySummary) {
					summary.Components++
				})
			}
		}

	case *relationship.RelationshipDefinition:
		if err != nil {
			handleModelOrRegistrantError(c, entity.Model.Name, err, isModelError, isRegistrantError)

			var attempt int
			withAttempts(host, func(attempts *EntityTypeCountWithErrors) {
				attempt = recordUUIDAttempt(attempts.Relationship, entity.GetID(), err)
			})
			if attempt == 1 {
				incrementSummary(host, func(summary *_models.EntitySummary) {
					summary.Relationships++
				})
			}
		}
	}
}

func handleModelOrRegistrantError(c connection.Connection, modelName string, err error, isModelError, isRegistrantError bool) {
	host := meshmodel.HostnameToPascalCase(c.Kind)

	switch {
	case isModelError:
		var attempt int
		withAttempts(host, func(attempts *EntityTypeCountWithErrors) {
			attempt = recordStringAttempt(attempts.Model, modelName, err)
		})
		if attempt == 1 {
			incrementSummary(host, func(summary *_models.EntitySummary) {
				summary.Models++
			})
		}
	case isRegistrantError:
		withAttempts(host, func(attempts *EntityTypeCountWithErrors) {
			recordStringAttempt(attempts.Registry, host, nil)
		})
	}
}

func FailedMsgCompute(failedMsg string, hostName string) (string, error) {
	registryLogMu.Lock()
	nonImportModel := LogHandler.NonImportModel[hostName]
	registryLogMu.Unlock()

	if nonImportModel.Models > 0 || nonImportModel.Components > 0 || nonImportModel.Relationships > 0 || nonImportModel.Policies > 0 {
		failedMsg = "Failed to import"
		appendIfNonZero := func(msg string, count int64, entityName string) string {
			if count > 0 {
				return fmt.Sprintf("%s %d %s", msg, count, entityName)
			}
			return msg
		}

		failedMsg = appendIfNonZero(failedMsg, nonImportModel.Models, "models")
		failedMsg = appendIfNonZero(failedMsg, nonImportModel.Components, "components")
		failedMsg = appendIfNonZero(failedMsg, nonImportModel.Relationships, "relationships")
		failedMsg = appendIfNonZero(failedMsg, nonImportModel.Policies, "policies")
	}
	return failedMsg, nil
}

func FailedEventCompute(hostname string, mesheryInstanceID core.Uuid, provider *models.Provider, userID string, ec *models.Broadcast) (string, error) {

	failedMsg, err := FailedMsgCompute("", hostname)
	if err != nil {
		return "", err
	}
	if failedMsg != "" {
		filePath := viper.GetString("REGISTRY_LOG_FILE")
		errorEventBuilder := events.NewEvent().FromOwner(mesheryInstanceID).FromSystem(mesheryInstanceID).WithCategory("registration").WithAction("get_summary")
		errorEventBuilder.WithSeverity(events.Error).WithDescription(failedMsg)
		errorEventBuilder.WithMetadata(map[string]interface{}{
			"Long_Description": fmt.Sprintf("One or more entities failed to register. The import process for registrant, %s, encountered the following issue: %s.", hostname, failedMsg),
			"DownloadLink":     filePath,
			"ViewLink":         filePath,
		})
		errorEvent := errorEventBuilder.Build()
		if userID != "" {
			_ = models.PersistAndPublishSystemEvent(*provider, ec, gofrs.FromStringOrNil(userID), errorEvent)
		} else {
			_, _ = (*provider).PersistSystemEvent(*errorEvent)
		}
	}
	return failedMsg, nil

}

func WriteLogsToFiles() error {
	filePath := viper.GetString("REGISTRY_LOG_FILE")

	// Initialize the formatted log message
	var logMessage strings.Builder

	// Copy the counters under the same locks the writers use, then format outside the lock.
	type attemptSnapshot struct {
		Model        map[string]EntityErrorCount
		Component    map[string]EntityErrorCount
		Relationship map[core.Uuid]EntityErrorCount
		Policy       map[core.Uuid]EntityErrorCount
		Registry     map[string]EntityErrorCount
	}

	registryLogMu.Lock()
	snapshots := make(map[string]attemptSnapshot, len(LogHandler.RegisterAttempts))
	for host, attempts := range LogHandler.RegisterAttempts {
		if attempts == nil {
			continue
		}
		attempts.mu.Lock()
		snapshots[host] = attemptSnapshot{
			Model:        cloneStringCounts(attempts.Model),
			Component:    cloneStringCounts(attempts.Component),
			Relationship: cloneUUIDCounts(attempts.Relationship),
			Policy:       cloneUUIDCounts(attempts.Policy),
			Registry:     cloneStringCounts(attempts.Registry),
		}
		attempts.mu.Unlock()
	}
	registryLogMu.Unlock()

	nonEmptyRegisterAttempts := make(map[string]*EntityTypeCountWithErrors)
	for host, attempts := range snapshots {
		nonEmptyEntity := EntityTypeCountWithErrors{
			Model:        filterEmpty(attempts.Model),
			Component:    filterEmpty(attempts.Component),
			Relationship: filterUUIDEmpty(attempts.Relationship),
			Policy:       filterUUIDEmpty(attempts.Policy),
			Registry:     filterEmpty(attempts.Registry),
		}
		if !isEmpty(&nonEmptyEntity) {
			nonEmptyRegisterAttempts[host] = &nonEmptyEntity
		}
	}

	// Iterate over non-empty register attempts and construct the log message.
	// Every entity type that collected a failure is written, not only components,
	// and the hosts and entity names are sorted so the file is stable between runs.
	hosts := make([]string, 0, len(nonEmptyRegisterAttempts))
	for host := range nonEmptyRegisterAttempts {
		hosts = append(hosts, host)
	}
	sort.Strings(hosts)

	for _, host := range hosts {
		attempts := nonEmptyRegisterAttempts[host]
		fmt.Fprintf(&logMessage, "%s failed to register:\n", host)
		writeEntityErrors(&logMessage, "Components", sortedEntityNames(attempts.Component), attempts.Component)
		writeEntityErrors(&logMessage, "Models", sortedEntityNames(attempts.Model), attempts.Model)
		writeEntityErrors(&logMessage, "Registry", sortedEntityNames(attempts.Registry), attempts.Registry)
		writeEntityErrors(&logMessage, "Relationships", sortedUUIDNames(attempts.Relationship), toEntityErrors(attempts.Relationship))
		writeEntityErrors(&logMessage, "Policies", sortedUUIDNames(attempts.Policy), toEntityErrors(attempts.Policy))
	}

	// Write the formatted log message to the file
	err := mutils.WriteToFile(filePath, logMessage.String())
	if err != nil {
		return meshmodel.ErrWritingRegisteryAttempts(err)
	}
	return nil
}

// sortedEntityNames returns the keys of counts in lexical order.
func sortedEntityNames(counts map[string]EntityErrorCount) []string {
	names := make([]string, 0, len(counts))
	for name := range counts {
		names = append(names, name)
	}
	sort.Strings(names)

	return names
}

// sortedUUIDNames returns the UUID keys of counts in lexical order.
func sortedUUIDNames(counts map[core.Uuid]EntityErrorCount) []string {
	names := make([]string, 0, len(counts))
	for name := range counts {
		names = append(names, name.String())
	}
	sort.Strings(names)

	return names
}

// toEntityErrors keys the UUID entries by their string form.
func toEntityErrors(counts map[core.Uuid]EntityErrorCount) map[string]EntityErrorCount {
	byName := make(map[string]EntityErrorCount, len(counts))
	for name, count := range counts {
		byName[name.String()] = count
	}

	return byName
}

// writeEntityErrors writes one header and its failures, and nothing at all when
// the entity type collected no failure.
func writeEntityErrors(logMessage *strings.Builder, header string, names []string, counts map[string]EntityErrorCount) {
	if len(names) == 0 {
		return
	}
	logMessage.WriteString("  " + header + ":\n")
	for _, name := range names {
		count := counts[name]
		logMessage.WriteString("    " + name + " (Attempt " + strconv.Itoa(count.Attempt) + "): " + entityErrorText(count) + "\n")
	}
}

// entityErrorText returns the recorded error, and never panics on an entry that
// counted attempts without recording an error.
func entityErrorText(count EntityErrorCount) string {
	if count.Error == nil {
		return "no error recorded"
	}

	return count.Error.Error()
}

func cloneStringCounts(in map[string]EntityErrorCount) map[string]EntityErrorCount {
	out := make(map[string]EntityErrorCount, len(in))
	for key, value := range in {
		out[key] = value
	}
	return out
}

func cloneUUIDCounts(in map[core.Uuid]EntityErrorCount) map[core.Uuid]EntityErrorCount {
	out := make(map[core.Uuid]EntityErrorCount, len(in))
	for key, value := range in {
		out[key] = value
	}
	return out
}

// filterEmpty removes empty entries from a map
func filterEmpty(m map[string]EntityErrorCount) map[string]EntityErrorCount {
	result := make(map[string]EntityErrorCount)
	for k, v := range m {
		if v.Attempt > 0 || v.Error != nil {
			result[k] = v
		}
	}
	return result
}

// filterUUIDEmpty removes empty entries from a map with UUID keys
func filterUUIDEmpty(m map[core.Uuid]EntityErrorCount) map[core.Uuid]EntityErrorCount {
	result := make(map[core.Uuid]EntityErrorCount)
	for k, v := range m {
		if v.Attempt > 0 || v.Error != nil {
			result[k] = v
		}
	}
	return result
}

// isEmpty checks if an EntityTypeCountWithErrors is empty
func isEmpty(e *EntityTypeCountWithErrors) bool {
	return len(e.Model) == 0 && len(e.Component) == 0 && len(e.Relationship) == 0 && len(e.Policy) == 0 && len(e.Registry) == 0
}
