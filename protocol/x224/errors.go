package x224

import "errors"

// Sentinel errors returned by X.224 framing and handshake decoders.
var (
	ErrSmallConnectionConfirmLength = errors.New("small connection confirm length")
	ErrWrongDataLength              = errors.New("wrong data length")
	ErrWrongConnectionConfirmCode   = errors.New("wrong connection confirm code")
)
