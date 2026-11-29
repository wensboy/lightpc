package bootstrap

import interError "github.com/wensboy/lightpc/backend/internal/error"

// ErrKeyInvalidMode reports a boot mode that the bootstrap does not dispatch.
const ErrKeyInvalidMode = "error::bootstrap::invalid_mode"
const ErrKeyUnrealized = "error::bootstrap::unrealized"

// BootstrapErrors lists every error published when the bootstrap dispatches a mode.
var BootstrapErrors = []interError.Option{
	{Key: ErrKeyInvalidMode, Code: interError.ErrCodeInvalidParam, Msg: "bootstrap: invalid boot mode"},
	{Key: ErrKeyUnrealized, Code: interError.ErrCodeOpFailed, Msg: "bootstrap: mode is unrealized"},
}
