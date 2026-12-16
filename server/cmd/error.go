package main

import "github.com/meshery/meshkit/errors"

// Please reference the following before contributing an error code:
// https://docs.meshery.io/project/contributing/contributing-error
// https://github.com/meshery/meshkit/blob/master/errors/errors.go
const (
	ErrCreatingUUIDInstanceCode                   = "meshery-server-1001"
	ErrRegisteringMesheryOAMTraitsCode            = "meshery-server-1002"
	ErrRegisteringMesheryOAMWorkloadsCode         = "meshery-server-1003"
	ErrRetrievingUserHomeDirectoryCode            = "meshery-server-1004"
	ErrCreatingUserDataDirectoryCode              = "meshery-server-1005"
	ErrCreatingMapPreferencePersisterInstanceCode = "meshery-server-1006"
	ErrDatabaseAutoMigrationCode                  = "meshery-server-1007"
	ErrInvalidURLSkippingProviderCode             = "meshery-server-1008"
	ErrListenAndServeCode                         = "meshery-server-1009"
	ErrCleaningUpLocalProviderCode                = "meshery-server-1010"
	ErrClosingDatabaseInstanceCode                = "meshery-server-1011"
	ErrInitializingRegistryManagerCode            = "meshery-server-1012"
	ErrInitializingKeysRegistrationCode           = "meshery-server-1013"
	ErrStartingMetricsServerCode                  = "meshery-server-1530"
	ErrInvalidGuestModeConfigCode                 = "meshery-server-1530"
	ErrGuestModeWithLocalProviderCode             = "meshery-server-1529"
)

func ErrStartingMetricsServer(err error) error {
	return errors.New(ErrStartingMetricsServerCode, errors.Alert, []string{"Error starting Prometheus metrics server"}, []string{err.Error()}, []string{"Check if METRICS_PORT is already bound to another process"}, []string{"Specify an open port for METRICS_PORT or unset it to disable"})
}

func ErrInitializingRegistryManager(err error) error {
	return errors.New(ErrInitializingRegistryManagerCode, errors.Fatal, []string{"could not initialize registry manager"}, []string{err.Error()}, []string{"could not migrate tables into the database"}, []string{"make sure the database instance passed is not nil"})
}

func ErrCreatingUUIDInstance(err error) error {
	return errors.New(ErrCreatingUUIDInstanceCode, errors.Fatal, []string{"Unable to create UUID instance"}, []string{"Unable to create UUID instance: ", err.Error()}, []string{}, []string{})
}

func ErrRegisteringMesheryOAMTraits(err error) error {
	return errors.New(ErrRegisteringMesheryOAMTraitsCode, errors.Alert, []string{"Error registering local OAM traits"}, []string{"Error registering local OAM traits: ", err.Error()}, []string{}, []string{})
}

func ErrRegisteringMesheryOAMWorkloads(err error) error {
	return errors.New(ErrRegisteringMesheryOAMWorkloadsCode, errors.Alert, []string{"Error registering local OAM workloads"}, []string{"Error registering local OAM workloads: ", err.Error()}, []string{}, []string{})
}

func ErrRetrievingUserHomeDirectory(err error) error {
	return errors.New(ErrRetrievingUserHomeDirectoryCode, errors.Fatal, []string{"Unable to retrieve the user's home directory"}, []string{"Unable to retrieve the user's home directory: ", err.Error()}, []string{}, []string{})
}

func ErrCreatingUserDataDirectory(dir string) error {
	return errors.New(ErrCreatingUserDataDirectoryCode, errors.Fatal, []string{"Unable to create the directory for storing user data at: ", dir}, []string{"Unable to create the directory for storing user data at: ", dir}, []string{}, []string{})
}

func ErrCreatingMapPreferencePersisterInstance(err error) error {
	return errors.New(ErrCreatingMapPreferencePersisterInstanceCode, errors.Fatal, []string{"Unable to create a new MapPreferencePersister instance"}, []string{"Unable to create a new MapPreferencePersister instance: ", err.Error()}, []string{}, []string{})
}

func ErrDatabaseAutoMigration(err error) error {
	return errors.New(ErrDatabaseAutoMigrationCode, errors.Fatal, []string{"Unable to auto migrate to database"}, []string{"Unable to auto migrate to database: ", err.Error()}, []string{}, []string{})
}

func ErrInvalidURLSkippingProvider(url string) error {
	return errors.New(ErrInvalidURLSkippingProviderCode, errors.Alert, []string{url, " is invalid url skipping provider"}, []string{url, " is invalid url skipping provider"}, []string{}, []string{})
}

func ErrListenAndServe(err error) error {
	return errors.New(ErrListenAndServeCode, errors.Fatal, []string{"ListenAndServe Error"}, []string{"ListenAndServe Error: ", err.Error()}, []string{}, []string{})
}

func ErrCleaningUpLocalProvider(err error) error {
	return errors.New(ErrCleaningUpLocalProviderCode, errors.Alert, []string{"Error cleaning up local provider"}, []string{"Error cleaning up local provider: ", err.Error()}, []string{}, []string{})
}

func ErrClosingDatabaseInstance(err error) error {
	return errors.New(ErrClosingDatabaseInstanceCode, errors.Alert, []string{"Error closing database instance"}, []string{"Error closing database instance: ", err.Error()}, []string{}, []string{})
}

func ErrInitializingKeysRegistration(err error) error {
	return errors.New(ErrInitializingKeysRegistrationCode, errors.Fatal, []string{"could not initialize keys registry manager"}, []string{err.Error()}, []string{"could not migrate tables into the database"}, []string{"make sure the database instance passed is not nil"})
}

func ErrInvalidGuestModeConfig(err error) error {
	return errors.New(
		ErrInvalidGuestModeConfigCode,
		errors.Fatal,
		[]string{"Guest mode is configured incorrectly"},
		[]string{"Meshery Server could not set up guest mode, so it stopped at start", " " + err.Error()},
		[]string{"GUEST_MODE is on and GUEST_COOKIE_SECRET is set to a value shorter than 32 bytes", "A rule in the guest allowlist built into the server is malformed"},
		[]string{"Set GUEST_COOKIE_SECRET to a random value of at least 32 bytes, or leave it unset to use a key generated at start (guest sessions then end when the server restarts and are not shared between replicas)", "A malformed allowlist rule is a defect in the server build: report it, and turn GUEST_MODE off until a fixed build is available"},
	)
}

func ErrGuestModeWithLocalProvider() error {
	return errors.New(
		ErrGuestModeWithLocalProviderCode,
		errors.Fatal,
		[]string{"Guest mode cannot run with the Local provider"},
		[]string{"GUEST_MODE is on and the Local provider is registered"},
		[]string{"The Local provider never gives a visitor a session token, so guest mode would treat every visitor as a guest and refuse everything a Local deployment serves without sign-in"},
		[]string{"Set PROVIDER to a remote provider so Local is not registered, or turn GUEST_MODE off"},
	)
}
