package oidc

import (
	"errors"
	"fmt"
)

// ErrInvalidProviderID is returned when a configured OIDC provider ID is
// empty, contains unsafe characters, or shadows a built-in provider.
var ErrInvalidProviderID = errors.New("oidc: invalid provider ID")

const maxProviderIDLength = 64

var reservedProviderIDs = map[string]struct{}{
	"discord": {},
	"github":  {},
	"google":  {},
	"rss":     {},
	"timer":   {},
	"webhook": {},
}

// ValidateProviderID checks that id is safe to use as a URL path segment and
// cookie component and does not shadow a built-in provider.
func ValidateProviderID(id string) error {
	if id == "" {
		return fmt.Errorf("%w: must not be empty", ErrInvalidProviderID)
	}
	if len(id) > maxProviderIDLength {
		return fmt.Errorf("%w: %q is too long", ErrInvalidProviderID, id)
	}
	if _, reserved := reservedProviderIDs[id]; reserved {
		return fmt.Errorf("%w: %q is reserved", ErrInvalidProviderID, id)
	}
	for i := 0; i < len(id); i++ {
		ch := id[i]
		if (ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9') || ch == '-' {
			continue
		}
		return fmt.Errorf("%w: %q must contain only lower-case letters, digits and hyphens", ErrInvalidProviderID, id)
	}
	if id[0] == '-' || id[len(id)-1] == '-' {
		return fmt.Errorf("%w: %q must start and end with a letter or digit", ErrInvalidProviderID, id)
	}
	return nil
}
