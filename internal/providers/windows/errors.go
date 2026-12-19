package windows

import "errors"

var (
	// ErrUnavailable is returned when a provider is not available on the current platform.
	ErrUnavailable = errors.New("unavailable")

	// ErrScopeDenied is returned when an action is denied due to capability scope.
	ErrScopeDenied = errors.New("scope_denied")
)
