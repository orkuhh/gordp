package mcs

import "errors"

// Sentinel errors returned by MCS protocol operations.
var (
	ErrChannelNotFound           = errors.New("channel not found")
	ErrUnknownConnectApplication = errors.New("unknown connect application")
	ErrUnknownDomainApplication  = errors.New("unknown domain application")
	ErrUnknownChannel            = errors.New("unknown channel")
	ErrDisconnectUltimatum       = errors.New("disconnect ultimatum")
)
