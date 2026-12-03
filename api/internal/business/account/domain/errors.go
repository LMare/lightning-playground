package domain

import "errors"

// Business errors of the accounts.
var (
	ErrInvalidCredentials  = errors.New("invalid username or password")
	ErrAccountNotFound     = errors.New("account not found")
	ErrUsernameTaken       = errors.New("username already taken")
	ErrNodeAlreadyAssigned = errors.New("node already assigned")
	ErrUnknownNode         = errors.New("unknown node")
	ErrAdminNodeFixed      = errors.New("the node of the admin cannot be changed")
	ErrInvalidUsername     = errors.New("invalid username")
	ErrPasswordTooShort    = errors.New("password too short")
	ErrPasswordTooLong     = errors.New("password too long")
	ErrPasswordMismatch    = errors.New("password confirmation does not match")
	ErrSessionInvalid      = errors.New("invalid session")
	ErrForbidden           = errors.New("forbidden")
	ErrSetupDone           = errors.New("setup already done")
	ErrInvalidSetupCode    = errors.New("invalid setup code")

	// Email and one-time tokens.
	ErrInvalidEmail = errors.New("invalid email address")
	ErrInvalidToken = errors.New("invalid or expired link")
	ErrEmailTaken   = errors.New("email already used")
	ErrMailDisabled = errors.New("sending mail is not configured")
	ErrNoEmail      = errors.New("the account has no email")

	// Node pool.
	ErrProvisioningUnsupported = errors.New("the platform cannot add nodes")
	ErrProvisioningConflict    = errors.New("another node request won the race")
	ErrNodeLimitReached        = errors.New("node limit reached")
	ErrNodeStarting            = errors.New("a node is still starting")
)
