package bootstrap

import interError "github.com/wensboy/lightpc/backend/internal/error"

const (
	// ErrKeyInvalidMode reports a boot mode that the bootstrap does not dispatch.
	ErrKeyInvalidMode = "error::bootstrap::invalid_mode"
	ErrKeyUnrealized  = "error::bootstrap::unrealized"
)

// BootstrapErrors lists every error published when the bootstrap dispatches a mode.
var BootstrapErrors = []interError.Option{
	{Key: ErrKeyInvalidMode, Code: interError.ErrCodeInvalidParam, Msg: "bootstrap: invalid boot mode"},
	{Key: ErrKeyUnrealized, Code: interError.ErrCodeOpFailed, Msg: "bootstrap: mode is unrealized"},
}
