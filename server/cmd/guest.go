package main

import "github.com/meshery/meshery/server/models"

// checkGuestModeProviders reports an error when the Local provider is still
// registered. Local never hands a visitor a session token, so every visitor
// would be a guest and guest mode would refuse the routes a Local deployment
// serves without sign-in. Pinning PROVIDER to a remote provider unregisters
// Local, so that is the way to run guest mode.
func checkGuestModeProviders(provs map[string]models.Provider) error {
	for _, p := range provs {
		if _, local := p.(*models.DefaultLocalProvider); local {
			return ErrGuestModeWithLocalProvider()
		}
	}
	return nil
}
