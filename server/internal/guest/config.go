package guest

import "fmt"

// Config is the guest mode setting of a Meshery server. It holds plain values,
// so this package needs no configuration library and the rules below can be
// tested without one.
type Config struct {
	// Enabled turns guest mode on. It is off unless the operator asks for it.
	Enabled bool
	// Secret is the key that signs guest cookies, used exactly as given, with
	// no trimming. It must be at least MinKeyLen bytes. When it is empty a
	// random key is generated, which is right for one replica and wrong for
	// several, since each would sign with a key the others do not know.
	Secret string
}

// NewSigner returns the Signer the configuration calls for, or nil when guest
// mode is off. The second result is true when no Secret was set and the key was
// generated for this run, so the caller can say that guest sessions will not
// survive a restart.
//
// A Secret that is set but too short is an error and is never replaced with a
// generated key: the operator asked for a key that works across restarts, and
// quietly giving them one that does not would hide a mistake.
func (c Config) NewSigner() (signer *Signer, generated bool, err error) {
	if !c.Enabled {
		return nil, false, nil
	}

	key := []byte(c.Secret)
	if c.Secret == "" {
		if key, err = GenerateKey(); err != nil {
			return nil, false, fmt.Errorf("guest: generating a signing key: %w", err)
		}
		generated = true
	}

	if signer, err = NewSigner(key, DefaultTTL); err != nil {
		return nil, false, fmt.Errorf("GUEST_COOKIE_SECRET: %w", err)
	}
	return signer, generated, nil
}
