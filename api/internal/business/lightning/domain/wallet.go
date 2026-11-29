package domain

import (
	"bytes"
	"errors"
)

var (
	// ErrWalletPasswordRequired is returned when the wallet password is empty.
	ErrWalletPasswordRequired = errors.New("wallet password required")
	// ErrInvalidWalletPassword is returned when the node rejects the wallet password.
	ErrInvalidWalletPassword = errors.New("invalid wallet password")
	// ErrWalletNotLocked is returned when the wallet is already unlocked, starting or active.
	ErrWalletNotLocked = errors.New("wallet is not locked")
	// ErrWalletNotCreated is returned when the node has no wallet yet.
	ErrWalletNotCreated = errors.New("wallet not created")
	// ErrWalletNotReady is returned when the wallet cannot answer queries yet (locked, starting, ...).
	ErrWalletNotReady = errors.New("wallet not ready")
	// ErrWalletPasswordTooShort is returned when a new wallet password is shorter than MinWalletPasswordLength.
	ErrWalletPasswordTooShort = errors.New("wallet password too short")
	// ErrWalletPasswordMismatch is returned when the confirmation does not match the password.
	ErrWalletPasswordMismatch = errors.New("wallet password confirmation mismatch")
	// ErrWalletAlreadyExists is returned when trying to create a wallet on a node that already has one.
	ErrWalletAlreadyExists = errors.New("wallet already exists")
)

// MinWalletPasswordLength is the minimum length LND accepts for a new wallet password.
const MinWalletPasswordLength = 8

// WalletState is the lifecycle state of a node's wallet, as seen by the playground.
type WalletState string

const (
	WalletNonExisting    WalletState = "non_existing"     // wallet not created yet
	WalletLocked         WalletState = "locked"           // needs the password
	WalletUnlocked       WalletState = "unlocked"         // unlocked, RPC server not ready
	WalletRPCActive      WalletState = "rpc_active"       // RPC up, server not fully ready
	WalletServerActive   WalletState = "server_active"    // fully ready
	WalletWaitingToStart WalletState = "waiting_to_start" // waiting for cluster leadership
	WalletUnknown        WalletState = "unknown"          // value LND sent that we do not know
	WalletUnreachable    WalletState = "unreachable"      // could not ask the node at all
)

// IsReady reports whether the lnrpc Lightning service can answer (GetInfo, ...).
func (s WalletState) IsReady() bool { return s == WalletRPCActive || s == WalletServerActive }

// IsFullyActive reports whether the node is fully ready (server_active): the only state where it
// is worth probing GetInfo to see if the RPC answers.
func (s WalletState) IsFullyActive() bool { return s == WalletServerActive }

// ValidateNewWalletPassword checks the password of a new wallet: required, at least
// MinWalletPasswordLength bytes, and matching its confirmation.
func ValidateNewWalletPassword(password, confirmation []byte) error {
	if len(password) == 0 {
		return ErrWalletPasswordRequired
	}
	if len(password) < MinWalletPasswordLength {
		return ErrWalletPasswordTooShort
	}
	if !bytes.Equal(password, confirmation) {
		return ErrWalletPasswordMismatch
	}
	return nil
}
