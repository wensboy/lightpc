package serviceHelpImpl

import (
	"encoding/json"
	"fmt"
)

const (
	// metaName is the file every documentation directory carries.
	metaName = "meta.json"

	// configKey is the subtree the service reads.
	configKey = "default.runtime.services.docs"
)

// decodeMeta reads one meta.json.
func decodeMeta(data []byte) (meta, error) {
	parsed := meta{}
	if err := json.Unmarshal(data, &parsed); err != nil {
		return meta{}, fmt.Errorf("decode %s: %w", metaName, err)
	}
	return parsed, nil
}
